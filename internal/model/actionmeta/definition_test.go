package actionmeta_test

import (
	"testing"

	"actionlint.kjanat.dev/v2/internal/model/actionmeta"
	"actionlint.kjanat.dev/v2/internal/model/calls"
)

func TestNewDefinitionCopiesMetadataAndNameSlices(t *testing.T) {
	t.Parallel()
	metadata, err := actionmeta.ParseActionMetadata("action.yml", []byte("name: test\ninputs:\n  token: {required: true}\noutputs:\n  result: {description: result}\nruns: {using: node24, main: index.js}\n"))
	if err != nil {
		t.Fatal(err)
	}
	definition := actionmeta.NewDefinition(metadata)
	metadata.Inputs["token"] = calls.Input{Name: "changed"}
	delete(metadata.Inputs, "token")
	delete(metadata.Outputs, "result")
	metadata.Runs.Using = "changed"
	names := definition.InputNames()
	names[0] = "changed"
	outputs := definition.OutputIDs()
	outputs[0] = "changed"
	input, exists := definition.Input("token")
	if !definition.Present() || !exists || input.Name != "token" || !input.Required || definition.Using() != "node24" || definition.InputNames()[0] != "token" || definition.OutputIDs()[0] != "result" {
		t.Fatal("definition retained writable manifest storage")
	}
}

func TestDockerBuiltinInputsPreserveDeclarations(t *testing.T) {
	t.Parallel()
	definition := actionmeta.ParseDefinition([]byte("name: test\nruns: {using: docker, image: Dockerfile}\ninputs:\n  Args: {description: args, required: true}\n  EntryPoint: {description: command, deprecationMessage: use args}\n"))
	args, declared := definition.Input("args")
	if !declared || !args.Required || args.Name != "Args" {
		t.Fatalf("args declaration=%+v", args)
	}
	entrypoint, declared := definition.Input("entrypoint")
	if !declared || !entrypoint.Deprecated || entrypoint.DeprecationMessage != "use args" {
		t.Fatalf("entrypoint declaration=%+v", entrypoint)
	}
	if names := definition.AvailableInputNames(); len(names) != 2 || names[0] != "Args" || names[1] != "EntryPoint" {
		t.Fatal(names)
	}
}
