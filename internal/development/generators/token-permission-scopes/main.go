package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"go/format"
	"io/fs"
	"maps"
	"os"
	"slices"
	"strings"

	"actionlint.kjanat.dev/v2/internal/development/generators/event-triggers/sources"
)

const pinnedRunnerWorkflowSchemaFileName = "workflow-v1.0.json"

var supportedPermissionAccessLevels = []string{"read", "write", "none"}

type pinnedRunnerWorkflowSchema struct {
	SourceURL string
	Contents  []byte
}

type permissionsMappingDefinition struct {
	Description string `json:"description"`
	Mapping     *struct {
		Properties map[string]jsontext.Value `json:"properties"`
	} `json:"mapping"`
}

type permissionLevelDefinition struct {
	Description string   `json:"description"`
	OneOf       []string `json:"one-of"`
	String      *struct {
		Constant string `json:"constant"`
	} `json:"string"`
}

type permissionScopeProperty struct {
	Description string `json:"description"`
	Type        string `json:"type"`
}

func decodeEveryMember(contents jsontext.Value, target any) error {
	return json.Unmarshal(contents, target, json.RejectUnknownMembers(true))
}

func loadPinnedRunnerWorkflowSchema(pinnedUpstreamFiles fs.FS) (pinnedRunnerWorkflowSchema, error) {
	manifestContents, err := fs.ReadFile(pinnedUpstreamFiles, "manifest.json")
	if err != nil {
		return pinnedRunnerWorkflowSchema{}, err
	}
	var manifest struct {
		Sources map[string]struct {
			URL    string `json:"url"`
			SHA256 string `json:"sha256"`
		} `json:"sources"`
	}
	if err := json.Unmarshal(manifestContents, &manifest); err != nil {
		return pinnedRunnerWorkflowSchema{}, fmt.Errorf("parse pinned source manifest: %w", err)
	}
	pin, ok := manifest.Sources[pinnedRunnerWorkflowSchemaFileName]
	if !ok || pin.URL == "" || pin.SHA256 == "" {
		return pinnedRunnerWorkflowSchema{}, fmt.Errorf("pinned source manifest has no url and sha256 for %s", pinnedRunnerWorkflowSchemaFileName)
	}
	schemaContents, err := fs.ReadFile(pinnedUpstreamFiles, pinnedRunnerWorkflowSchemaFileName)
	if err != nil {
		return pinnedRunnerWorkflowSchema{}, err
	}
	digest := sha256.Sum256(schemaContents)
	if hex.EncodeToString(digest[:]) != pin.SHA256 {
		return pinnedRunnerWorkflowSchema{}, fmt.Errorf("pinned source digest mismatch: %s", pinnedRunnerWorkflowSchemaFileName)
	}
	return pinnedRunnerWorkflowSchema{SourceURL: pin.URL, Contents: schemaContents}, nil
}

func definitionReference(property jsontext.Value) (string, error) {
	var name string
	if err := json.Unmarshal(property, &name); err == nil {
		return name, nil
	}
	var object permissionScopeProperty
	if err := decodeEveryMember(property, &object); err != nil {
		return "", err
	}
	if object.Type == "" {
		return "", errors.New("missing definition reference")
	}
	return object.Type, nil
}

func parsePermissionScopesFromRunnerWorkflowSchema(schemaContents []byte) (map[string][]string, error) {
	var schema struct {
		Definitions map[string]jsontext.Value `json:"definitions"`
	}
	if err := json.Unmarshal(schemaContents, &schema); err != nil {
		return nil, fmt.Errorf("parse runner workflow schema: %w", err)
	}
	definitions := schema.Definitions
	var permissions struct {
		OneOf []string `json:"one-of"`
	}
	if contents, ok := definitions["permissions"]; ok {
		if err := json.Unmarshal(contents, &permissions); err != nil {
			return nil, fmt.Errorf(`runner workflow schema definition "permissions": %w`, err)
		}
	}
	if !slices.Contains(permissions.OneOf, "permissions-mapping") {
		return nil, errors.New(`runner workflow schema path changed: definition "permissions" no longer accepts "permissions-mapping"`)
	}
	permissionsMappingContents, ok := definitions["permissions-mapping"]
	if !ok {
		return nil, errors.New(`runner workflow schema has no definition "permissions-mapping"`)
	}
	var permissionsMapping permissionsMappingDefinition
	if err := decodeEveryMember(permissionsMappingContents, &permissionsMapping); err != nil {
		return nil, fmt.Errorf(`runner workflow schema definition "permissions-mapping": %w`, err)
	}
	if permissionsMapping.Mapping == nil || len(permissionsMapping.Mapping.Properties) == 0 {
		return nil, errors.New(`runner workflow schema definition "permissions-mapping" has no scope properties`)
	}
	scopeProperties := permissionsMapping.Mapping.Properties
	var resolveAccessLevels func(definitionName string, visiting []string) ([]string, error)
	resolveAccessLevels = func(definitionName string, visiting []string) ([]string, error) {
		if slices.Contains(visiting, definitionName) {
			return nil, fmt.Errorf("permission level definition %q refers to itself", definitionName)
		}
		definitionContents, ok := definitions[definitionName]
		if !ok {
			return nil, fmt.Errorf("unknown permission level definition %q", definitionName)
		}
		var definition permissionLevelDefinition
		if err := decodeEveryMember(definitionContents, &definition); err != nil {
			return nil, fmt.Errorf("permission level definition %q: %w", definitionName, err)
		}
		switch {
		case definition.String != nil && len(definition.OneOf) == 0:
			level := definition.String.Constant
			if !slices.Contains(supportedPermissionAccessLevels, level) {
				return nil, fmt.Errorf("permission level definition %q has unsupported constant %q; supported constants are %s", definitionName, level, strings.Join(supportedPermissionAccessLevels, ", "))
			}
			return []string{level}, nil
		case definition.String == nil && len(definition.OneOf) > 0:
			var levels []string
			for _, alternative := range definition.OneOf {
				alternativeLevels, err := resolveAccessLevels(alternative, slices.Concat(visiting, []string{definitionName}))
				if err != nil {
					return nil, err
				}
				for _, level := range alternativeLevels {
					if slices.Contains(levels, level) {
						return nil, fmt.Errorf("permission level definition %q lists %q twice", definitionName, level)
					}
					levels = append(levels, level)
				}
			}
			return levels, nil
		default:
			return nil, fmt.Errorf("permission level definition %q is neither a string constant nor a one-of list", definitionName)
		}
	}
	accessLevelsByPermissionScope := make(map[string][]string, len(scopeProperties))
	for _, scopeName := range slices.Sorted(maps.Keys(scopeProperties)) {
		definitionName, err := definitionReference(scopeProperties[scopeName])
		if err != nil {
			return nil, fmt.Errorf("permission scope %q: %w", scopeName, err)
		}
		levels, err := resolveAccessLevels(definitionName, nil)
		if err != nil {
			return nil, fmt.Errorf("permission scope %q: %w", scopeName, err)
		}
		accessLevelsByPermissionScope[scopeName] = levels
	}
	return accessLevelsByPermissionScope, nil
}

func renderGeneratedPermissionScopesSource(pinnedUpstreamFiles fs.FS) ([]byte, error) {
	schema, err := loadPinnedRunnerWorkflowSchema(pinnedUpstreamFiles)
	if err != nil {
		return nil, err
	}
	accessLevelsByPermissionScope, err := parsePermissionScopesFromRunnerWorkflowSchema(schema.Contents)
	if err != nil {
		return nil, err
	}
	var source bytes.Buffer
	fmt.Fprintln(&source, "// Code generated by actionlint/internal/development/generators/token-permission-scopes. DO NOT EDIT.")
	fmt.Fprintln(&source)
	fmt.Fprintln(&source, "package permissions")
	fmt.Fprintln(&source)
	fmt.Fprintf(&source, "// Source: %s\n", schema.SourceURL)
	fmt.Fprintln(&source, "var accessLevelsByPermissionScope = map[string][]string{")
	for _, scopeName := range slices.Sorted(maps.Keys(accessLevelsByPermissionScope)) {
		fmt.Fprintf(&source, "%q: {", scopeName)
		for index, level := range accessLevelsByPermissionScope[scopeName] {
			if index > 0 {
				fmt.Fprint(&source, ", ")
			}
			fmt.Fprintf(&source, "%q", level)
		}
		fmt.Fprintln(&source, "},")
	}
	fmt.Fprintln(&source, "}")
	return format.Source(source.Bytes())
}

func writeGeneratedPermissionScopesFile(pinnedUpstreamFiles fs.FS, destinationPath string) error {
	generatedSource, err := renderGeneratedPermissionScopesSource(pinnedUpstreamFiles)
	if err != nil {
		return err
	}
	return os.WriteFile(destinationPath, generatedSource, 0o644)
}

func run(arguments []string) error {
	if len(arguments) != 1 {
		return errors.New("usage: token-permission-scopes <generated-go-file>")
	}
	return writeGeneratedPermissionScopesFile(sources.PinnedUpstreamFiles, arguments[0])
}

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
