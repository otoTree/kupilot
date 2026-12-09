package lifecycle

import "testing"

func TestMachinesRejectInvalidTransitions(t *testing.T) {
	for name, machine := range map[string]Machine{"operation": Operation, "provisioning": Provisioning, "release": Release, "domain": Domain, "volume": Volume} {
		if _, err := machine.Transition("succeeded", "start"); err == nil {
			t.Fatalf("%s accepted an invalid terminal transition", name)
		}
	}
}

func TestReleaseGovernancePath(t *testing.T) {
	state := "draft"
	for _, event := range []string{"precheck", "approve", "approve", "execute", "observe", "succeed"} {
		next, err := Release.Transition(state, event)
		if err != nil {
			t.Fatal(err)
		}
		state = next
	}
	if state != "succeeded" {
		t.Fatalf("expected succeeded, got %s", state)
	}
}
