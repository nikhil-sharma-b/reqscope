package project

import (
	"regexp"
	"strconv"
	"strings"
)

type pathStep struct {
	key   string
	index int
	kind  byte
}

var pathMember = regexp.MustCompile(`^[\pL_][\pL\pN_]*`)

// parseJSONPath accepts the child selectors used by checks and comparison
// rules: .member, [index] and [*]. JSON Pointers cover arbitrary literal keys.
func parseJSONPath(path string) ([]pathStep, error) {
	if len(path) > 1024 || !strings.HasPrefix(path, "$") {
		return nil, Fail("invalid_input", "JSON path must start with $ and be at most 1024 bytes")
	}
	var steps []pathStep
	for rest := path[1:]; rest != ""; {
		switch rest[0] {
		case '.':
			key := pathMember.FindString(rest[1:])
			if key == "" {
				return nil, Fail("invalid_input", "expected a member name after .")
			}
			steps = append(steps, pathStep{kind: '.', key: key})
			rest = rest[1+len(key):]
		case '[':
			end := strings.IndexByte(rest, ']')
			if end < 0 {
				return nil, Fail("invalid_input", "missing ] in JSON path")
			}
			token := rest[1:end]
			if token == "*" {
				steps = append(steps, pathStep{kind: '*'})
			} else {
				i, err := strconv.Atoi(token)
				if err != nil || i < 0 || strconv.Itoa(i) != token {
					return nil, Fail("invalid_input", "expected a nonnegative array index or * inside []")
				}
				steps = append(steps, pathStep{kind: '[', index: i})
			}
			rest = rest[end+1:]
		default:
			return nil, Fail("invalid_input", "expected .member, [index] or [*] in JSON path")
		}
	}
	return steps, nil
}

func pointerToken(key string) string {
	return strings.ReplaceAll(strings.ReplaceAll(key, "~", "~0"), "/", "~1")
}

// visitJSONPath visits values selected by steps until visit returns false.
func visitJSONPath(v any, steps []pathStep, visit func(any) bool) bool {
	if len(steps) == 0 {
		return visit(v)
	}
	step, tail := steps[0], steps[1:]
	switch x := v.(type) {
	case map[string]any:
		if step.kind == '*' {
			for _, child := range x {
				if !visitJSONPath(child, tail, visit) {
					return false
				}
			}
		} else if child, ok := x[step.key]; step.kind == '.' && ok {
			return visitJSONPath(child, tail, visit)
		}
	case []any:
		if step.kind == '*' {
			for _, child := range x {
				if !visitJSONPath(child, tail, visit) {
					return false
				}
			}
		} else if step.kind == '[' && step.index < len(x) {
			return visitJSONPath(x[step.index], tail, visit)
		}
	}
	return true
}
