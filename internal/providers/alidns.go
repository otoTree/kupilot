package providers

import (
	"context"
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
)

const aliDNSVersion = "2015-01-09"

type AliDNSProvider struct {
	Endpoint        string
	AccessKeyID     string
	AccessKeySecret string
	Zone            string
	Client          *http.Client
	Now             func() time.Time
	Nonce           func() string
}

type TXTResolver interface {
	LookupTXT(context.Context, string) ([]string, error)
}

type RoutedDNSProvider struct {
	Managed     DNSProvider
	ManagedZone string
	Resolver    TXTResolver
}

func (p *RoutedDNSProvider) Upsert(ctx context.Context, record DNSRecord) error {
	if p.Managed == nil || !dnsNameInZone(record.Name, p.ManagedZone) {
		return fmt.Errorf("DNS write is outside the managed zone")
	}
	return p.Managed.Upsert(ctx, record)
}

func (p *RoutedDNSProvider) Lookup(ctx context.Context, name, typ string) ([]DNSRecord, error) {
	if p.Managed != nil && dnsNameInZone(name, p.ManagedZone) {
		return p.Managed.Lookup(ctx, name, typ)
	}
	if !strings.EqualFold(strings.TrimSpace(typ), "TXT") {
		return nil, fmt.Errorf("public DNS fallback supports TXT ownership lookup only")
	}
	resolver := p.Resolver
	if resolver == nil {
		resolver = net.DefaultResolver
	}
	values, err := resolver.LookupTXT(ctx, strings.Trim(strings.TrimSpace(name), "."))
	if err != nil {
		return nil, fmt.Errorf("public TXT lookup failed: %w", err)
	}
	records := make([]DNSRecord, 0, len(values))
	for _, value := range values {
		records = append(records, DNSRecord{Name: strings.Trim(strings.TrimSpace(name), "."), Type: "TXT", Value: value})
	}
	return records, nil
}

func (p *RoutedDNSProvider) Delete(ctx context.Context, record DNSRecord) error {
	if p.Managed == nil || !dnsNameInZone(record.Name, p.ManagedZone) {
		return fmt.Errorf("DNS delete is outside the managed zone")
	}
	return p.Managed.Delete(ctx, record)
}

func dnsNameInZone(name, zone string) bool {
	name = strings.ToLower(strings.Trim(strings.TrimSpace(name), "."))
	zone = strings.ToLower(strings.Trim(strings.TrimSpace(zone), "."))
	return zone != "" && (name == zone || strings.HasSuffix(name, "."+zone))
}

type aliDNSRecord struct {
	RecordID string `json:"RecordId"`
	RR       string `json:"RR"`
	Type     string `json:"Type"`
	Value    string `json:"Value"`
	TTL      int    `json:"TTL"`
}

func (p *AliDNSProvider) Upsert(ctx context.Context, record DNSRecord) error {
	rr, typ, err := p.validateRecord(record)
	if err != nil {
		return err
	}
	records, err := p.describe(ctx, rr, typ)
	if err != nil {
		return err
	}
	params := map[string]string{"RR": rr, "Type": typ, "Value": record.Value, "TTL": strconv.Itoa(record.TTL)}
	action := "AddDomainRecord"
	params["DomainName"] = p.zone()
	if len(records) > 0 {
		action = "UpdateDomainRecord"
		delete(params, "DomainName")
		params["RecordId"] = records[0].RecordID
	}
	return p.call(ctx, action, params, nil)
}

func (p *AliDNSProvider) Lookup(ctx context.Context, name, typ string) ([]DNSRecord, error) {
	rr, normalizedType, err := p.recordParts(name, typ)
	if err != nil {
		return nil, err
	}
	items, err := p.describe(ctx, rr, normalizedType)
	if err != nil {
		return nil, err
	}
	records := make([]DNSRecord, 0, len(items))
	for _, item := range items {
		if item.RR == rr && strings.EqualFold(item.Type, normalizedType) {
			records = append(records, DNSRecord{Name: p.recordName(item.RR), Type: strings.ToUpper(item.Type), Value: item.Value, TTL: item.TTL})
		}
	}
	return records, nil
}

func (p *AliDNSProvider) Delete(ctx context.Context, record DNSRecord) error {
	rr, typ, err := p.recordParts(record.Name, record.Type)
	if err != nil {
		return err
	}
	items, err := p.describe(ctx, rr, typ)
	if err != nil {
		return err
	}
	for _, item := range items {
		if item.RR == rr && strings.EqualFold(item.Type, typ) && (record.Value == "" || item.Value == record.Value) {
			if err = p.call(ctx, "DeleteDomainRecord", map[string]string{"RecordId": item.RecordID}, nil); err != nil {
				return err
			}
		}
	}
	return nil
}

func (p *AliDNSProvider) describe(ctx context.Context, rr, typ string) ([]aliDNSRecord, error) {
	var response struct {
		DomainRecords struct {
			Record []aliDNSRecord `json:"Record"`
		} `json:"DomainRecords"`
	}
	err := p.call(ctx, "DescribeDomainRecords", map[string]string{"DomainName": p.zone(), "RRKeyWord": rr, "TypeKeyWord": typ, "SearchMode": "EXACT", "PageSize": "100"}, &response)
	return response.DomainRecords.Record, err
}

func (p *AliDNSProvider) call(ctx context.Context, action string, actionParams map[string]string, output any) error {
	if strings.TrimSpace(p.AccessKeyID) == "" || strings.TrimSpace(p.AccessKeySecret) == "" || p.zone() == "" {
		return fmt.Errorf("AliDNS provider configuration is incomplete")
	}
	now := time.Now().UTC
	if p.Now != nil {
		now = p.Now
	}
	nonce := uuid.NewString()
	if p.Nonce != nil {
		nonce = p.Nonce()
	}
	params := map[string]string{
		"Format": "JSON", "Version": aliDNSVersion, "AccessKeyId": p.AccessKeyID,
		"SignatureMethod": "HMAC-SHA1", "SignatureVersion": "1.0", "SignatureNonce": nonce,
		"Timestamp": now().UTC().Format("2006-01-02T15:04:05Z"), "Action": action,
	}
	for key, value := range actionParams {
		params[key] = value
	}
	params["Signature"] = aliDNSSignature("POST", params, p.AccessKeySecret)
	body := url.Values{}
	for key, value := range params {
		body.Set(key, value)
	}
	endpoint := strings.TrimSpace(p.Endpoint)
	if endpoint == "" {
		endpoint = "https://alidns.aliyuncs.com/"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(body.Encode()))
	if err != nil {
		return fmt.Errorf("build AliDNS request: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	client := p.Client
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	response, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("AliDNS %s request failed: %w", action, err)
	}
	defer response.Body.Close()
	data, err := io.ReadAll(io.LimitReader(response.Body, 1<<20+1))
	if err != nil {
		return fmt.Errorf("read AliDNS %s response: %w", action, err)
	}
	if len(data) > 1<<20 {
		return fmt.Errorf("AliDNS %s response exceeds limit", action)
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		var failure struct {
			Code string `json:"Code"`
		}
		_ = json.Unmarshal(data, &failure)
		if failure.Code == "" {
			failure.Code = "HTTP_" + strconv.Itoa(response.StatusCode)
		}
		return fmt.Errorf("AliDNS %s failed: %s", action, failure.Code)
	}
	if output != nil && len(data) > 0 {
		if err = json.Unmarshal(data, output); err != nil {
			return fmt.Errorf("decode AliDNS %s response: %w", action, err)
		}
	}
	return nil
}

func (p *AliDNSProvider) validateRecord(record DNSRecord) (string, string, error) {
	if strings.TrimSpace(record.Value) == "" || record.TTL < 1 || record.TTL > 86400 {
		return "", "", fmt.Errorf("invalid AliDNS record")
	}
	return p.recordParts(record.Name, record.Type)
}

func (p *AliDNSProvider) recordParts(name, typ string) (string, string, error) {
	name = strings.ToLower(strings.Trim(strings.TrimSpace(name), "."))
	typ = strings.ToUpper(strings.TrimSpace(typ))
	zone := p.zone()
	if zone == "" || (name != zone && !strings.HasSuffix(name, "."+zone)) {
		return "", "", fmt.Errorf("DNS name is outside the configured AliDNS zone")
	}
	if typ != "A" && typ != "AAAA" && typ != "CNAME" && typ != "TXT" {
		return "", "", fmt.Errorf("unsupported AliDNS record type")
	}
	rr := "@"
	if name != zone {
		rr = strings.TrimSuffix(name, "."+zone)
	}
	if rr == "" || len(rr) > 253 {
		return "", "", fmt.Errorf("invalid AliDNS record name")
	}
	return rr, typ, nil
}

func (p *AliDNSProvider) zone() string {
	return strings.ToLower(strings.Trim(strings.TrimSpace(p.Zone), "."))
}
func (p *AliDNSProvider) recordName(rr string) string {
	if rr == "@" {
		return p.zone()
	}
	return rr + "." + p.zone()
}

func aliDNSSignature(method string, params map[string]string, secret string) string {
	keys := make([]string, 0, len(params))
	for key := range params {
		if key != "Signature" {
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, key := range keys {
		parts = append(parts, aliDNSPercentEncode(key)+"="+aliDNSPercentEncode(params[key]))
	}
	canonical := strings.Join(parts, "&")
	stringToSign := strings.ToUpper(method) + "&%2F&" + aliDNSPercentEncode(canonical)
	mac := hmac.New(sha1.New, []byte(secret+"&"))
	_, _ = mac.Write([]byte(stringToSign))
	return base64.StdEncoding.EncodeToString(mac.Sum(nil))
}

func aliDNSPercentEncode(value string) string {
	return strings.ReplaceAll(strings.ReplaceAll(strings.ReplaceAll(url.QueryEscape(value), "+", "%20"), "%7E", "~"), "%2F", "%2F")
}
