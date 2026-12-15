package bundle

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"
)

type handler struct {
	source, override string
	builder          builder
}

// ValidateHandler checks a known Terraform expression without touching the
// filesystem or running a language toolchain.
func ValidateHandler(target, expression string) error {
	_, err := parseHandler(target, expression)
	return err
}

func parseHandler(target, expression string) (handler, error) {
	source, override, explicit := strings.Cut(expression, ">>")
	source, override = strings.TrimSpace(source), strings.TrimSpace(override)
	if source == "" || strings.IndexFunc(source, unicode.IsControl) >= 0 {
		return handler{}, errors.New("handler requires a source or project file path")
	}
	if explicit {
		if strings.Contains(override, ">>") || strings.HasPrefix(override, ">") {
			return handler{}, errors.New("use a single >> between the file path and the Lambda handler")
		}
		if err := validateLambdaHandler(override); err != nil {
			return handler{}, fmt.Errorf("invalid handler after >>: %w", err)
		}
	}
	ext := filepath.Ext(source)
	b, err := selectBuilder(target, ext)
	if err != nil {
		return handler{}, err
	}
	if explicit && !b.allowsOverride {
		return handler{}, fmt.Errorf("%s handlers for %s register their own entry point and do not support >>", ext, target)
	}
	return handler{source: source, override: override, builder: b}, nil
}

// Lambda accepts a single non-whitespace string. Leave language-specific
// punctuation (for example Java and .NET's ::) intact.
func validateLambdaHandler(name string) error {
	if name == "" || utf8.RuneCountInString(name) > 128 || strings.IndexFunc(name, unicode.IsSpace) >= 0 || strings.IndexFunc(name, unicode.IsControl) >= 0 {
		return errors.New("expected a Lambda handler of 1 to 128 characters without whitespace or control characters")
	}
	return nil
}

func fixedHandler(name string) func(Request, []File) (string, error) {
	return func(Request, []File) (string, error) { return name, nil }
}

func scriptHandler(r Request, _ []File) (string, error) {
	base := filepath.Base(r.Entrypoint)
	return strings.TrimSuffix(base, filepath.Ext(base)) + ".handler", nil
}
