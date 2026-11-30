package updater

import (
	"strconv"
	"strings"
)

type parsedSemVer struct {
	major  int
	minor  int
	patch  int
	prerelease []string
	valid  bool
}

func parseSemVer(raw string) parsedSemVer {
	s := strings.TrimSpace(raw)
	if s == "" {
		return parsedSemVer{}
	}
	s = strings.TrimPrefix(s, "v")
	s = strings.TrimPrefix(s, "V")
	if idx := strings.IndexByte(s, '+'); idx >= 0 {
		s = s[:idx]
	}
	var prePart string
	if idx := strings.IndexByte(s, '-'); idx >= 0 {
		prePart = s[idx+1:]
		s = s[:idx]
	}
	parts := strings.Split(s, ".")
	if len(parts) < 2 || len(parts) > 3 {
		return parsedSemVer{}
	}
	maj, err := strconv.Atoi(parts[0])
	if err != nil || maj < 0 {
		return parsedSemVer{}
	}
	min, err := strconv.Atoi(parts[1])
	if err != nil || min < 0 {
		return parsedSemVer{}
	}
	pat := 0
	if len(parts) == 3 {
		pat, err = strconv.Atoi(parts[2])
		if err != nil || pat < 0 {
			return parsedSemVer{}
		}
	}
	var pre []string
	if prePart != "" {
		pre = strings.Split(prePart, ".")
	}
	return parsedSemVer{
		major:      maj,
		minor:      min,
		patch:      pat,
		prerelease: pre,
		valid:      true,
	}
}

// NormalizeVersion returns a canonical "vX.Y.Z..." string when raw is valid SemVer,
// or the trimmed original string otherwise.
func NormalizeVersion(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if parseSemVer(s).valid {
		if strings.HasPrefix(s, "v") || strings.HasPrefix(s, "V") {
			return "v" + s[1:]
		}
		return "v" + s
	}
	return s
}

// IsDevVersion reports whether raw represents a local development or pseudo-version build.
func IsDevVersion(raw string) bool {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" || s == "(devel)" {
		return true
	}
	if strings.Contains(s, "-dev") || strings.Contains(s, "+dirty") || strings.HasPrefix(s, "v0.0.0-") || strings.HasPrefix(s, "0.0.0-") {
		return true
	}
	return !parseSemVer(s).valid
}

// CompareVersions compares two SemVer strings according to SemVer 2.0.0 precedence.
// Returns -1 if a < b, 0 if a == b, and +1 if a > b.
func CompareVersions(a, b string) int {
	pa := parseSemVer(a)
	pb := parseSemVer(b)
	if !pa.valid && !pb.valid {
		return strings.Compare(strings.TrimSpace(a), strings.TrimSpace(b))
	}
	if !pa.valid {
		return -1
	}
	if !pb.valid {
		return 1
	}
	if pa.major != pb.major {
		return cmpInt(pa.major, pb.major)
	}
	if pa.minor != pb.minor {
		return cmpInt(pa.minor, pb.minor)
	}
	if pa.patch != pb.patch {
		return cmpInt(pa.patch, pb.patch)
	}
	// Core versions match: release > prerelease.
	if len(pa.prerelease) == 0 && len(pb.prerelease) == 0 {
		return 0
	}
	if len(pa.prerelease) == 0 {
		return 1
	}
	if len(pb.prerelease) == 0 {
		return -1
	}
	n := len(pa.prerelease)
	if len(pb.prerelease) < n {
		n = len(pb.prerelease)
	}
	for i := 0; i < n; i++ {
		if pa.prerelease[i] == pb.prerelease[i] {
			continue
		}
		na, errA := strconv.Atoi(pa.prerelease[i])
		nb, errB := strconv.Atoi(pb.prerelease[i])
		switch {
		case errA == nil && errB == nil:
			return cmpInt(na, nb)
		case errA == nil:
			return -1 // numeric identifiers have lower precedence than non-numeric
		case errB == nil:
			return 1
		default:
			return strings.Compare(pa.prerelease[i], pb.prerelease[i])
		}
	}
	return cmpInt(len(pa.prerelease), len(pb.prerelease))
}

// IsNewer reports whether latest is strictly newer than current.
func IsNewer(current, latest string) bool {
	if strings.TrimSpace(latest) == "" {
		return false
	}
	if !parseSemVer(latest).valid {
		return false
	}
	return CompareVersions(current, latest) < 0
}

func cmpInt(a, b int) int {
	if a < b {
		return -1
	}
	if a > b {
		return 1
	}
	return 0
}
