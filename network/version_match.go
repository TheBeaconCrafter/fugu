package network

import (
	"strings"

	"github.com/hashicorp/go-version"
)

// MatchVersion reports whether a detected version v matches the expression expr. Forms:
//
//	"26.2"            26.2 and its patches (26.2, 26.2.1, ...); "26" matches every 26.x
//	"1.21.x", "26.*"  the same prefix match, written out
//	"26.0+"           26.0 and later
//	">=26.0"          a comparison: =, !=, >, >=, <, <=, ~> (several joined with "," must all hold)
//	"26.0 - 26.2"     an inclusive range, where the upper end includes its patches (26.2.5)
//
// Unknown versions (empty or unparsable) never match a version expression, so a selection never picks a server
// whose version Fugu could not tell. Expressions that cannot be parsed match nothing; ValidateVersionExpr reports them.
func MatchVersion(expr, v string) bool {
	expr = strings.TrimSpace(expr)
	cur, err := parseMCVersion(v)
	if err != nil || expr == "" {
		return false
	}
	ok, err := evalVersionExpr(expr, cur)
	return err == nil && ok
}

// ValidateVersionExpr returns an error when expr is not a version expression MatchVersion understands.
func ValidateVersionExpr(expr string) error {
	expr = strings.TrimSpace(expr)
	if expr == "" {
		return Invalid("empty version expression")
	}
	probe, _ := version.NewVersion("1.0")
	if _, err := evalVersionExpr(expr, probe); err != nil {
		return Invalid("version %q: %v", expr, err)
	}
	return nil
}

func matchAnyVersion(exprs []string, v string) bool {
	for _, e := range exprs {
		if MatchVersion(e, v) {
			return true
		}
	}
	return false
}

func parseMCVersion(v string) (*version.Version, error) {
	return version.NewVersion(strings.TrimPrefix(strings.TrimSpace(v), "v"))
}

func evalVersionExpr(expr string, cur *version.Version) (bool, error) {
	switch {
	case strings.HasSuffix(expr, "+"):
		min, err := parseMCVersion(strings.TrimSuffix(expr, "+"))
		if err != nil {
			return false, err
		}
		return cur.Core().GreaterThanOrEqual(min) || cur.GreaterThanOrEqual(min), nil
	case strings.ContainsAny(expr, "<>=!~"):
		c, err := version.NewConstraint(expr)
		if err != nil {
			return false, err
		}
		// a pre-release (26.1-rc1) is compared by its release so ">=26.0" picks 26.1 snapshots too
		return c.Check(cur) || c.Check(cur.Core()), nil
	case strings.Contains(expr, " - "):
		parts := strings.SplitN(expr, " - ", 2)
		lo, err := parseMCVersion(parts[0])
		if err != nil {
			return false, err
		}
		hiExpr := strings.TrimSpace(parts[1])
		if _, err := parseMCVersion(trimWildcard(hiExpr)); err != nil {
			return false, err
		}
		if cur.Core().LessThan(lo) {
			return false, nil
		}
		hi, _ := parseMCVersion(trimWildcard(hiExpr))
		return !cur.Core().GreaterThan(hi) || prefixMatch(trimWildcard(hiExpr), cur), nil
	default:
		p := trimWildcard(expr)
		if _, err := parseMCVersion(p); err != nil {
			return false, err
		}
		return prefixMatch(p, cur), nil
	}
}

func trimWildcard(s string) string {
	s = strings.TrimSpace(s)
	for _, suf := range []string{".x", ".X", ".*"} {
		s = strings.TrimSuffix(s, suf)
	}
	return s
}

// prefixMatch reports whether cur starts with the numeric segments of p ("26.2" matches 26.2.0 and 26.2.3).
func prefixMatch(p string, cur *version.Version) bool {
	want := strings.Split(p, ".")
	have := cur.Segments()
	if len(want) > len(have) {
		return false
	}
	for i, w := range want {
		pv, err := version.NewVersion(w)
		if err != nil || pv.Segments()[0] != have[i] {
			return false
		}
	}
	return true
}
