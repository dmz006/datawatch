package git

import "strings"

// RefNameProblem applies git check-ref-format rules and says what is wrong, or "".
// It is exported so every caller that takes a ref name refuses the same ones.
func RefNameProblem(v string) string {
	if strings.ContainsAny(v, " ~^:?*[\\") {
		return "forbidden character"
	}
	if v == "@" || strings.Contains(v, "..") || strings.Contains(v, "@{") ||
		strings.Contains(v, "//") || strings.HasPrefix(v, "/") ||
		strings.HasSuffix(v, "/") || strings.HasSuffix(v, ".") {
		return "malformed ref"
	}
	for _, part := range strings.Split(v, "/") {
		if strings.HasPrefix(part, ".") || strings.HasSuffix(part, ".lock") {
			return "malformed ref"
		}
	}
	return ""
}
