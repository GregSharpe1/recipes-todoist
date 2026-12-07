package app

import "testing"

func TestParseMethodFieldsNormalizesWithoutRemovingDuplicates(t *testing.T) {
	got := parseMethodFields([]string{"  Mix ingredients\n thoroughly  ", "", "Mix ingredients\n thoroughly", "  Bake  "})
	want := []string{"Mix ingredients\n thoroughly", "Mix ingredients\n thoroughly", "Bake"}
	if len(got) != len(want) {
		t.Fatalf("parseMethodFields() = %#v, want %#v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("parseMethodFields()[%d] = %q, want %q", i, got[i], want[i])
		}
	}
}

func TestBBCImageHostAllowlist(t *testing.T) {
	t.Parallel()

	tests := []struct {
		host    string
		allowed bool
	}{
		{host: "ichef.bbci.co.uk", allowed: true},
		{host: "ichef.bbc.co.uk", allowed: true},
		{host: "images.production.immediate.co.uk", allowed: true},
		{host: "images.production.immediate.co.uk.evil.test", allowed: false},
		{host: "ichef.bbci.co.uk.evil.test", allowed: false},
		{host: "example.com", allowed: false},
	}

	for _, tt := range tests {
		t.Run(tt.host, func(t *testing.T) {
			if got := isAllowedImportImageHost(tt.host); got != tt.allowed {
				t.Fatalf("isAllowedImportImageHost(%q) = %v, want %v", tt.host, got, tt.allowed)
			}
		})
	}
}
