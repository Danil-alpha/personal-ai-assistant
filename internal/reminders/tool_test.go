package reminders

import (
	"testing"
	"time"
)

func TestParseRemindAt(t *testing.T) {
	when, err := parseRemindAt("2026-12-07T09:00:00+03:00")
	if err != nil {
		t.Fatalf("RFC3339 with offset: %v", err)
	}
	if _, offset := when.Zone(); offset != 3*3600 {
		t.Fatalf("RFC3339 with offset: zone offset = %d, want %d", offset, 3*3600)
	}

	when, err = parseRemindAt("2026-12-07 09:00")
	if err != nil {
		t.Fatalf("naive format: %v", err)
	}
	if when.Location() != time.Local {
		t.Fatalf("naive format: location = %v, want local", when.Location())
	}

	for _, raw := range []string{"завтра утром", "  ", "2026-13-40 09:00"} {
		if _, err := parseRemindAt(raw); err == nil {
			t.Errorf("parseRemindAt(%q): expected error, got nil", raw)
		}
	}
}
