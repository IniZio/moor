package domain_test

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

const defaultPayload = `{"repository":{"full_name":"example-org/shop-web"},"pull_request":{"html_url":"https://example/pull/1","body":null,"title":""}}`

func TestATemplateDefaultFillsAFieldThatIsAbsentEmptyOrNull(t *testing.T) {
	inputs := map[string]string{"env": "staging", "empty": ""}
	cases := []struct{ name, in, want string }{
		{"absent", "[${{ event.pull_request.head.sha || 'none' }}]", "[none]"},
		{"whole branch absent", "[${{ event.nope.deeper || 'none' }}]", "[none]"},
		{"empty", "[${{ event.pull_request.title || 'none' }}]", "[none]"},
		{"null", "[${{ event.pull_request.body || 'none' }}]", "[none]"},
		{"absent input", "[${{ inputs.nope || 'dev' }}]", "[dev]"},
		{"empty input", "[${{ inputs.empty || 'dev' }}]", "[dev]"},
		{"present", "[${{ event.pull_request.html_url || 'none' }}]", "[https://example/pull/1]"},
		{"present input", "[${{ inputs.env || 'dev' }}]", "[staging]"},
		{"no spaces", "[${{event.nope||'none'}}]", "[none]"},
		{"empty default", "[${{ event.nope || '' }}]", "[]"},
		{"doubled quote is one quote", "[${{ event.nope || 'it''s' }}]", "[it's]"},
		{"default with spaces and punctuation", "[${{ event.nope || 'a b, c.' }}]", "[a b, c.]"},
		{"default holding bars", "[${{ event.nope || 'a || b' }}]", "[a || b]"},
	}
	for _, c := range cases {
		got, err := domain.FillTemplate(c.in, json.RawMessage(defaultPayload), inputs)
		if err != nil || got != c.want {
			t.Errorf("%s: got %q, %v, want %q", c.name, got, err, c.want)
		}
	}
}

func TestAFieldWithoutADefaultThatIsAbsentStillFails(t *testing.T) {
	cases := []struct{ name, in, expr, msg string }{
		{"event path", "${{ event.pull_request.head.sha }}", "event.pull_request.head.sha", "no such path in the event"},
		{"input", "${{ inputs.nope }}", "inputs.nope", "no such input"},
		{"null", "${{ event.pull_request.body }}", "event.pull_request.body", "the value is null"},
	}
	for _, c := range cases {
		_, err := domain.FillTemplate(c.in, json.RawMessage(defaultPayload), map[string]string{})
		var te *domain.TemplateError
		if !errors.As(err, &te) || te.Expr != c.expr || !strings.Contains(te.Msg, c.msg) {
			t.Errorf("%s: err = %v, want %q: %q", c.name, err, c.expr, c.msg)
		}
	}
}

func TestADefaultDoesNotHideAValueThatIsNotText(t *testing.T) {
	for _, in := range []string{"${{ event.pull_request || 'none' }}", "${{ event.repository || 'none' }}"} {
		if _, err := domain.FillTemplate(in, json.RawMessage(defaultPayload), nil); !errors.Is(err, domain.ErrBadTemplate) || !strings.Contains(err.Error(), "object") {
			t.Errorf("%s: err = %v, want the object refusal", in, err)
		}
	}
	if _, err := domain.FillTemplate("${{ event.a || 'none' }}", json.RawMessage("{"), nil); !errors.Is(err, domain.ErrBadTemplate) {
		t.Errorf("a payload that is no object with a default: err = %v", err)
	}
}

func TestAMalformedDefaultIsATemplateErrorWithoutAPayload(t *testing.T) {
	bad := []struct{ name, in, expr string }{
		{"not quoted", "${{ event.a || none }}", "event.a || none"},
		{"double quotes", "${{ event.a || \"none\" }}", "event.a || \"none\""},
		{"quote not closed", "${{ event.a || 'none }}", "event.a || 'none"},
		{"nothing after", "${{ event.a || }}", "event.a ||"},
		{"text after the literal", "${{ event.a || 'x' 'y' }}", "event.a || 'x' 'y'"},
		{"a path as the default", "${{ event.a || event.b }}", "event.a || event.b"},
		{"a second default", "${{ event.a || 'x' || 'y' }}", "event.a || 'x' || 'y'"},
		{"no path on the left", "${{ || 'x' }}", "|| 'x'"},
		{"left is not event or inputs", "${{ secrets.a || 'x' }}", "secrets.a || 'x'"},
		{"left is inputs alone", "${{ inputs || 'x' }}", "inputs || 'x'"},
		{"single bar", "${{ event.a | 'x' }}", "event.a | 'x'"},
	}
	for _, c := range bad {
		err := domain.CheckTemplate("line one\n" + c.in)
		var te *domain.TemplateError
		if !errors.As(err, &te) || !errors.Is(err, domain.ErrBadTemplate) {
			t.Errorf("%s: err = %v", c.name, err)
			continue
		}
		if te.Line != 2 || te.Expr != c.expr || !strings.Contains(te.Msg, "supported") {
			t.Errorf("%s: got line %d expr %q msg %q", c.name, te.Line, te.Expr, te.Msg)
		}
	}
	if err := domain.CheckTemplate("${{ event.a || 'x' }} ${{ inputs.b || '' }}"); err != nil {
		t.Errorf("a well-formed default: %v", err)
	}
}
