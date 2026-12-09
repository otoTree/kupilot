package config

import "testing"

func TestProductionRuntimeRejectsDevelopmentSecurityBypasses(t *testing.T) {
	t.Parallel()
	if err := ValidateAPISecurity(API{RuntimeMode: "production", AuthMode: "dev"}); err == nil {
		t.Fatal("production API accepted the development principal")
	}
	if err := ValidateSchedulerSecurity(Scheduler{RuntimeMode: "production", DNSMode: "fake"}); err == nil {
		t.Fatal("production Scheduler accepted FakeDNS")
	}
	if err := ValidateAgentHubSecurity("production", true); err == nil {
		t.Fatal("production Agent Hub accepted plaintext transport")
	}
}

func TestProductionRuntimeAcceptsSecureConfiguration(t *testing.T) {
	t.Parallel()
	if err := ValidateAPISecurity(API{RuntimeMode: "production", AuthMode: "oidc"}); err != nil {
		t.Fatal(err)
	}
	if err := ValidateSchedulerSecurity(Scheduler{RuntimeMode: "production", DNSMode: "alidns"}); err != nil {
		t.Fatal(err)
	}
	if err := ValidateAgentHubSecurity("production", false); err != nil {
		t.Fatal(err)
	}
}

func TestRuntimeModeRejectsUnknownValues(t *testing.T) {
	t.Parallel()
	if err := ValidateAPISecurity(API{RuntimeMode: "typo", AuthMode: "oidc"}); err == nil {
		t.Fatal("unknown runtime mode was accepted")
	}
	if err := ValidateSchedulerSecurity(Scheduler{RuntimeMode: "", DNSMode: "alidns"}); err == nil {
		t.Fatal("empty runtime mode was accepted")
	}
	if err := ValidateAgentHubSecurity("staging", false); err == nil {
		t.Fatal("ambiguous runtime mode was accepted")
	}
}

func TestExpectedMigrationVersionTracksLatestMigration(t *testing.T) {
	t.Setenv("KUPILOT_RUNTIME_MODE", "development")
	if version := LoadAPI().ExpectedMigrationVersion; version != 35 {
		t.Fatalf("API readiness expects schema %d, want 35", version)
	}
}
