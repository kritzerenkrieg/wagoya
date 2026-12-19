package llm

import "testing"

// orEffort maps an effort to what OpenRouter takes; "none" turns thinking off.
func TestEffortMapping(t *testing.T) {
	for in, want := range map[string]string{"none": "none", "minimal": "minimal", "": "low", "medium": "medium", "xhigh": "high", "max": "high", "bogus": "low"} {
		if got := orEffort(in); got != want {
			t.Errorf("orEffort(%q) = %q, want %q", in, got, want)
		}
	}
}
