package protocol

import "path/filepath"

// pathOutsideRootMessage is the single, closed message PathWithinRoot ever
// returns for a rejection. Keeping it a fixed allowlist of one string
// (rather than interpolating the offending path into the message) means a
// future wording change is a loud, single-line diff instead of a silent
// drift that differential fuzzing would otherwise have to rediscover.
const pathOutsideRootMessage = "path escapes root"

// PathWithinRoot resolves value against root and rejects anything that
// would land outside it — the daemon's root-containment guarantee. Uses
// filepath.Rel + filepath.IsLocal rather than a string-prefix check:
// prefix checks are fooled by sibling directories that merely share a
// prefix (root "/a/b" vs "/a/bc"), and don't catch ".." segments that
// Join/Clean would otherwise silently resolve outward.
func PathWithinRoot(root, value string) (string, error) {
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return "", &Error{Code: CodePathOutsideRoot, Message: pathOutsideRootMessage}
	}
	absValue, err := filepath.Abs(filepath.Join(root, value))
	if err != nil {
		return "", &Error{Code: CodePathOutsideRoot, Message: pathOutsideRootMessage}
	}
	rel, err := filepath.Rel(absRoot, absValue)
	if err != nil || !filepath.IsLocal(rel) {
		return "", &Error{Code: CodePathOutsideRoot, Message: pathOutsideRootMessage}
	}
	return absValue, nil
}
