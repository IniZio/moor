package web

import (
	"cmp"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/IniZio/moor/internal/domain"
)

// inputPrefix starts the name of each field that gives an input of a saved task, so none meets another field of the page.
const inputPrefix = "inputs."

// inputsForm is a form that gives a saved task's inputs: the id of the box its fields sit in, and the box's classes.
type inputsForm struct {
	ID, Class string
	// Toast says a refusal also as a toast, for a form whose fields may not be those of the arm that refused.
	Toast bool
}

var (
	// runInputs is the fields in the Run menu of a saved task, one under the other.
	runInputs = inputsForm{ID: "runfields", Class: "flex flex-col gap-1.5"}
	// tryInputs is the same fields in the Try row, which fills its own line. Its two arms may declare other inputs than
	// the saved task's live version the fields come from, so a refusal also comes as a toast.
	tryInputs = inputsForm{ID: "tryfields", Class: "flex basis-full flex-col gap-1.5", Toast: true}
)

// inputField is one declared input as a field of the form.
type inputField struct {
	ID, Name, Description, Value, Error string
	Kind                                domain.InputType
	Options                             []string
	Required, Checked                   bool
}

// Describe is the ids of the words under the field, for the field to point at.
func (f inputField) Describe() string { return f.ID + "-help " + f.ID + "-error" }

// inputsView is the fields of a form: one for each declared input, in the order the saved task declares them.
type inputsView struct {
	inputsForm
	Fields []inputField
}

// inputsViewOf is the fields for the declared inputs, each with the value given, else its default. bad, when it is
// not nil, puts its words beside the field at fault.
func inputsViewOf(f inputsForm, declared []domain.Input, given map[string]string, bad *domain.InputsError) inputsView {
	v := inputsView{inputsForm: f, Fields: make([]inputField, len(declared))}
	for i, in := range declared {
		field := inputField{
			ID: f.ID + "-" + strconv.Itoa(i), Name: in.Name, Description: in.Description, Required: in.Required,
			Kind: cmp.Or(in.Type, domain.InputString), Options: in.Options,
		}
		if value, ok := given[in.Name]; ok {
			field.Value = value
		} else if in.Default != nil {
			field.Value = *in.Default
		}
		field.Checked = field.Value == "true"
		if bad != nil && bad.Input == in.Name {
			field.Error = bad.Why + "."
		}
		v.Fields[i] = field
	}
	return v
}

// inputsParams is what the Run menu's Start posts: the repository or link, the agent and each input.
func inputsParams(spec domain.TaskSpec) string {
	params := []string{"input", "harness"}
	for _, in := range spec.DispatchInputs() {
		params = append(params, inputPrefix+in.Name)
	}
	return strings.Join(params, ",")
}

// formInputs reads the inputs a form posted, by name. A box left empty gives no value, so the input's default or its
// being required decides. A name that comes twice, as a ticked box does after the false that stands for it unticked,
// takes its last value.
func formInputs(form url.Values) map[string]string {
	var out map[string]string
	for key, values := range form {
		name, ok := strings.CutPrefix(key, inputPrefix)
		if !ok || len(values) == 0 || values[len(values)-1] == "" {
			continue
		}
		if out == nil {
			out = map[string]string{}
		}
		out[name] = values[len(values)-1]
	}
	return out
}

// inputsRefused answers a form's start that was refused for one of its inputs with the form's fields drawn again, the
// values given kept and the words of the refusal beside the field at fault, and says it did. A start that did not come
// from the form, or whose refusal is at no one field, is left to answer as it does. A page posts a key for each field it
// drew, so a refusal at an input the form posted no key for has no field to sit beside and comes as a toast too.
func inputsRefused(w http.ResponseWriter, r *http.Request, err error, f inputsForm, given map[string]string) bool {
	var bad *domain.InputsError
	if !isHTMX(r) || !errors.As(err, &bad) || bad.Input == "" {
		return false
	}
	w.Header().Set("HX-Reswap", "none")
	msg := ""
	if _, drawn := r.PostForm[inputPrefix+bad.Input]; f.Toast || !drawn {
		msg = bad.Error() + "."
	}
	render(w, r, http.StatusUnprocessableEntity, inputsRefusal(inputsViewOf(f, bad.Declared, given, bad), msg))
	return true
}

// inputMode is the keyboard a phone offers for a field: numbers for a number, the usual one for text.
func inputMode(kind domain.InputType) string {
	if kind == domain.InputNumber {
		return "decimal"
	}
	return "text"
}
