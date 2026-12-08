// Package helperrelease describes the macOS bundle embedded in one controller image.
package helperrelease

import (
	"encoding/hex"
	"errors"
	"math"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

// Package records the identity and size of the finished, sealed disk image.
type Package struct {
	Release        string   `json:"release"`
	Build          int      `json:"build"`
	Protocol       int      `json:"protocol"`
	Architectures  []string `json:"architectures"`
	MinimumMacOS   string   `json:"minimumMacOS"`
	SizeBytes      int64    `json:"sizeBytes"`
	SHA256         string   `json:"sha256"`
	SourceRevision string   `json:"sourceRevision,omitempty"`
}

type ProtocolRange struct {
	Min int `json:"min"`
	Max int `json:"max"`
}

type Metadata struct {
	ControllerVersion string         `json:"controllerVersion"`
	HelperProtocols   *ProtocolRange `json:"helperProtocols,omitempty"`
	Package           *Package       `json:"package"`
}

// ValidLabel accepts a single line intended for a release label in the menu.
func ValidLabel(s string) bool {
	return len(s) > 0 && len(s) <= 96 && strings.TrimSpace(s) == s && strings.IndexFunc(s, unicode.IsControl) < 0
}

func (r ProtocolRange) Valid() bool {
	return r.Min > 0 && r.Max >= r.Min && r.Max <= math.MaxInt32
}

func (r ProtocolRange) Includes(protocol int) bool { return r.Min <= protocol && protocol <= r.Max }

func (p Package) Validate() error {
	if !ValidLabel(p.Release) || p.Build < 1 || p.Build > math.MaxInt32 || p.Protocol < 1 || p.Protocol > math.MaxInt32 {
		return errors.New("invalid helper release identity")
	}
	if p.SizeBytes < 1 || p.SizeBytes > 256<<20 || !hexDigest(p.SHA256, 64) {
		return errors.New("invalid helper package size or SHA-256 digest")
	}
	if p.SourceRevision != "" && !hexDigest(p.SourceRevision, 40) {
		return errors.New("invalid helper package source revision")
	}
	if _, ok := systemVersion(p.MinimumMacOS); !ok {
		return errors.New("invalid minimum macOS version")
	}
	if len(p.Architectures) < 1 || len(p.Architectures) > 2 {
		return errors.New("invalid helper architecture list")
	}
	for i, arch := range p.Architectures {
		if (arch != "arm64" && arch != "amd64") || slices.Contains(p.Architectures[:i], arch) {
			return errors.New("invalid helper architecture")
		}
	}
	return nil
}

func hexDigest(s string, length int) bool {
	if len(s) != length {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil
}

// Supports matches the native executable slice and the minimum macOS deployment version.
func (p Package) Supports(architecture, osVersion string) bool {
	minimum, ok := systemVersion(p.MinimumMacOS)
	if !ok {
		return false
	}
	installed, ok := systemVersion(osVersion)
	return ok && slices.Compare(installed[:], minimum[:]) >= 0 && slices.Contains(p.Architectures, architecture)
}

func systemVersion(s string) ([3]uint64, bool) {
	var result [3]uint64
	parts := strings.Split(s, ".")
	if len(parts) > 3 {
		return result, false
	}
	for i, part := range parts {
		n, err := strconv.ParseUint(part, 10, 16)
		if err != nil {
			return result, false
		}
		result[i] = n
	}
	return result, result[0] > 0
}
