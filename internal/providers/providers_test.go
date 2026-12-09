package providers

import (
	"errors"
	"testing"
)

func TestSimulatorCannotRunInProduction(t *testing.T) {
	if err := (Simulator{Production: false}).Validate(); err != nil {
		t.Fatal(err)
	}
	if err := (Simulator{Production: true}).Validate(); !errors.Is(err, ErrSimulatorInProduction) {
		t.Fatalf("expected production guard, got %v", err)
	}
}
