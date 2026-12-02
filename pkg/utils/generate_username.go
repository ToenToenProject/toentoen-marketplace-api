package utils

import (
	"crypto/rand"
	"fmt"
	"math/big"
	"regexp"
	"strings"
)

var nonAlphaNumUserRegex = regexp.MustCompile(`[^a-z0-9_]`)

// GenerateCleanBaseUsername extracts a clean, readable username base from an email or phone identifier
// without adding random role/character suffixes.
func GenerateCleanBaseUsername(identifier string) string {
	identifier = strings.TrimSpace(strings.ToLower(identifier))
	base := identifier

	if atIdx := strings.Index(base, "@"); atIdx != -1 {
		base = base[:atIdx]
	} else if base != "" {
		// Phone identifier: avoid exposing full phone number as public username.
		digits := regexp.MustCompile(`[^0-9]`).ReplaceAllString(base, "")
		if len(digits) >= 4 {
			return "user" + digits[len(digits)-4:]
		}
		return "user"
	}

	base = nonAlphaNumUserRegex.ReplaceAllString(base, "")
	if len(base) > 20 {
		base = base[:20]
	}
	if base == "" {
		return "user"
	}
	return base
}

// GenerateDefaultFirstName returns a clean default display name (email prefix without random suffixes, or "Pengguna" for phone).
func GenerateDefaultFirstName(identifier string) string {
	clean := strings.TrimSpace(identifier)
	if atIdx := strings.Index(clean, "@"); atIdx != -1 {
		prefix := strings.TrimSpace(clean[:atIdx])
		if len(prefix) > 30 {
			prefix = prefix[:30]
		}
		if prefix != "" {
			return prefix
		}
	}
	return "Pengguna"
}

// GenerateRandomUsername generates a sanitized, collision-resistant username with an optional role indicator.
func GenerateRandomUsername(identifier string, rolePrefix ...string) string {
	identifier = strings.TrimSpace(strings.ToLower(identifier))
	base := identifier

	// Strip domain part from email inputs.
	if atIdx := strings.Index(base, "@"); atIdx != -1 {
		base = base[:atIdx]
	}

	// Retain alphanumeric characters and underscores only.
	base = nonAlphaNumUserRegex.ReplaceAllString(base, "")
	if len(base) > 12 {
		base = base[:12]
	}
	if base == "" {
		base = "user"
	}

	role := ""
	if len(rolePrefix) > 0 && strings.TrimSpace(rolePrefix[0]) != "" {
		r := strings.ToLower(strings.TrimSpace(rolePrefix[0]))
		switch r {
		case "customer":
			role = "c"
		case "owner":
			role = "o"
		case "business_admin":
			role = "adm"
		default:
			if len(r) > 3 {
				role = r[:3]
			} else {
				role = r
			}
		}
	}

	n, _ := rand.Int(rand.Reader, big.NewInt(900000))
	randNum := 100000 + n.Int64()

	if role != "" {
		return fmt.Sprintf("%s_%s%d", base, role, randNum)
	}
	return fmt.Sprintf("%s_%d", base, randNum)
}