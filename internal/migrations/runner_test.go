package migrations

import "testing"

func TestUpSection(t *testing.T) {
	value, err := upSection("-- +goose Up\nSELECT 1;\n-- +goose Down\nSELECT 2;")
	if err != nil || value != "SELECT 1;" {
		t.Fatalf("unexpected section %q: %v", value, err)
	}
}
