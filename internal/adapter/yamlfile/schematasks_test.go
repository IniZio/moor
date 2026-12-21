package yamlfile

import "testing"

func TestTheSchemaTakesPermissionsTasksAsAListOfNames(t *testing.T) {
	text := "name: a\non:\n  workflow_dispatch: {}\npermissions:\n  tasks: [Project map]\nprompt: p\n"
	if _, err := ParseTaskSpec([]byte(text)); err != nil {
		t.Fatalf("the parser refuses it: %v", err)
	}
	if err := validates(t, compile(t, TaskSpecSchema()), text); err != nil {
		t.Errorf("the schema refuses a list of names: %v", err)
	}
	inlined := "name: a\non:\n  workflow_dispatch: {}\npermissions:\n  tasks:\n    - name: x\n      prompt: y\nprompt: p\n"
	if validates(t, compile(t, TaskSpecSchema()), inlined) == nil {
		t.Error("the schema took an inlined task")
	}
}
