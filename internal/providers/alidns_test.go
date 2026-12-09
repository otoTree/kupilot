package providers

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestAliDNSProviderSignsAndReconcilesExactRecords(t *testing.T) {
	const secret = "test-secret-must-not-leak"
	var mu sync.Mutex
	var record *aliDNSRecord
	actions := []string{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(r.Form.Encode(), secret) {
			t.Fatal("AccessKey secret leaked into AliDNS request")
		}
		params := map[string]string{}
		for key := range r.Form {
			params[key] = r.Form.Get(key)
		}
		signature := params["Signature"]
		delete(params, "Signature")
		if signature != aliDNSSignature(r.Method, params, secret) {
			t.Fatalf("invalid AliDNS signature for %s", params["Action"])
		}
		mu.Lock()
		defer mu.Unlock()
		action := params["Action"]
		actions = append(actions, action)
		w.Header().Set("Content-Type", "application/json")
		switch action {
		case "DescribeDomainRecords":
			items := []aliDNSRecord{}
			if record != nil && record.RR == params["RRKeyWord"] && record.Type == params["TypeKeyWord"] {
				items = append(items, *record)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"DomainRecords": map[string]any{"Record": items}})
		case "AddDomainRecord", "UpdateDomainRecord":
			record = &aliDNSRecord{RecordID: "record-1", RR: params["RR"], Type: params["Type"], Value: params["Value"], TTL: 60}
			_ = json.NewEncoder(w).Encode(map[string]string{"RecordId": record.RecordID})
		case "DeleteDomainRecord":
			record = nil
			_ = json.NewEncoder(w).Encode(map[string]string{"RecordId": params["RecordId"]})
		default:
			http.Error(w, `{"Code":"Unsupported"}`, http.StatusBadRequest)
		}
	}))
	defer server.Close()

	provider := &AliDNSProvider{
		Endpoint: server.URL, AccessKeyID: "test-key", AccessKeySecret: secret, Zone: "apps.example.com", Client: server.Client(),
		Now: func() time.Time { return time.Date(2026, 7, 23, 2, 0, 0, 0, time.UTC) }, Nonce: func() string { return "nonce-1" },
	}
	ctx := context.Background()
	input := DNSRecord{Name: "demo.apps.example.com", Type: "CNAME", Value: "gateway.example.net", TTL: 60}
	if err := provider.Upsert(ctx, input); err != nil {
		t.Fatal(err)
	}
	input.Value = "gateway-2.example.net"
	if err := provider.Upsert(ctx, input); err != nil {
		t.Fatal(err)
	}
	records, err := provider.Lookup(ctx, input.Name, input.Type)
	if err != nil || len(records) != 1 || records[0].Value != input.Value || records[0].Name != input.Name {
		t.Fatalf("AliDNS exact lookup diverged: %+v err=%v", records, err)
	}
	if err = provider.Delete(ctx, input); err != nil {
		t.Fatal(err)
	}
	if len(actions) < 7 || actions[0] != "DescribeDomainRecords" || actions[1] != "AddDomainRecord" || actions[3] != "UpdateDomainRecord" || actions[len(actions)-1] != "DeleteDomainRecord" {
		t.Fatalf("unexpected AliDNS action sequence: %v", actions)
	}
}

func TestAliDNSProviderRejectsZoneEscapeAndRedactsServerErrors(t *testing.T) {
	const secret = "never-print-this-secret"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"Code":"Forbidden","Message":"credential detail"}`))
	}))
	defer server.Close()
	provider := &AliDNSProvider{Endpoint: server.URL, AccessKeyID: "key", AccessKeySecret: secret, Zone: "example.com", Client: server.Client()}
	if _, err := provider.Lookup(context.Background(), "outside.test", "TXT"); err == nil {
		t.Fatal("AliDNS accepted a name outside its configured zone")
	}
	err := provider.Upsert(context.Background(), DNSRecord{Name: "app.example.com", Type: "TXT", Value: "value", TTL: 60})
	if err == nil || strings.Contains(err.Error(), secret) || strings.Contains(err.Error(), "credential detail") {
		t.Fatalf("AliDNS error was missing or leaked sensitive detail: %v", err)
	}
}

type txtResolverStub struct{ values []string }

func (r txtResolverStub) LookupTXT(context.Context, string) ([]string, error) { return r.values, nil }

func TestRoutedDNSProviderUsesPublicTXTOnlyOutsideManagedZone(t *testing.T) {
	managed := NewFakeDNSProvider()
	routed := &RoutedDNSProvider{Managed: managed, ManagedZone: "apps.example.com", Resolver: txtResolverStub{values: []string{"ownership-token"}}}
	ctx := context.Background()
	if err := routed.Upsert(ctx, DNSRecord{Name: "demo.apps.example.com", Type: "CNAME", Value: "gateway.example.net", TTL: 60}); err != nil {
		t.Fatal(err)
	}
	managedRecords, err := routed.Lookup(ctx, "demo.apps.example.com", "CNAME")
	if err != nil || len(managedRecords) != 1 {
		t.Fatalf("managed zone did not route to AliDNS-compatible provider: %+v err=%v", managedRecords, err)
	}
	publicRecords, err := routed.Lookup(ctx, "_kubepilot.customer.example", "TXT")
	if err != nil || len(publicRecords) != 1 || publicRecords[0].Value != "ownership-token" {
		t.Fatalf("custom-domain TXT did not use public resolver: %+v err=%v", publicRecords, err)
	}
	if _, err = routed.Lookup(ctx, "customer.example", "CNAME"); err == nil {
		t.Fatal("public resolver fallback allowed a non-TXT lookup")
	}
	if err = routed.Upsert(ctx, DNSRecord{Name: "customer.example", Type: "CNAME", Value: "gateway.example.net", TTL: 60}); err == nil {
		t.Fatal("DNS write escaped the managed zone")
	}
}
