package helperrelease

import (
	"strings"
	"testing"
)

// Only a bounded, verifiable, supported native package may be advertised or installed.
func TestPackageValidation(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*Package)
	}{
		{"control in release", func(p *Package) { p.Release = "v1\nspoof" }},
		{"negative build", func(p *Package) { p.Build = -1 }},
		{"invalid protocol", func(p *Package) { p.Protocol = 0 }},
		{"excessive size", func(p *Package) { p.SizeBytes = 1 << 40 }},
		{"invalid digest", func(p *Package) { p.SHA256 = strings.Repeat("x", 64) }},
		{"incomplete architecture", func(p *Package) { p.Architectures = nil }},
		{"duplicate slices", func(p *Package) { p.Architectures = []string{"arm64", "arm64"} }},
		{"unknown architecture", func(p *Package) { p.Architectures = []string{"unknown"} }},
		{"invalid minimum version", func(p *Package) { p.MinimumMacOS = "13..3" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := Package{Release: "A1", Build: 1, Protocol: 1, Architectures: []string{"arm64"}, MinimumMacOS: "13.0", SizeBytes: 1024, SHA256: strings.Repeat("a", 64)}
			if err := p.Validate(); err != nil {
				t.Fatalf("Validate(valid package) = %v, want nil", err)
			}
			tc.change(&p)
			if err := p.Validate(); err == nil {
				t.Errorf("Validate(%s) = nil, want error", tc.name)
			}
		})
	}
}
