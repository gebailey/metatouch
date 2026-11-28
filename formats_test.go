package main

import "testing"

// Keeps the --formats table in sync with the handlers map.
func TestFormatsMatchHandlers(t *testing.T) {
	seen := map[string]bool{}
	for _, f := range formats {
		if _, ok := handlers[f.kind]; !ok {
			t.Errorf("formats lists %q, which has no handler", f.kind)
		}
		seen[f.kind] = true
	}
	for k := range handlers {
		if !seen[k] {
			t.Errorf("handler %q missing from formats", k)
		}
	}
}
