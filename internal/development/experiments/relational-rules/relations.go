// Package relationalrules exports workflow facts as relations and reimplements the id and job-needs rules as queries over them.
package relationalrules

import (
	"maps"
	"slices"
	"strings"

	"actionlint.kjanat.dev/v2/internal/base/sourcetext"
	"actionlint.kjanat.dev/v2/internal/model/workflows"
	"actionlint.kjanat.dev/v2/internal/model/workflows/definition"
)

type IdentifierEvidence struct {
	Text      string
	Present   bool
	Dynamic   bool
	Start     sourcetext.Position
	Reference sourcetext.Reference
}

type JobDeclarationRow struct {
	JobKey           string
	Identifier       IdentifierEvidence
	DeclarationStart sourcetext.Position
}

type JobNeedsEdgeRow struct {
	JobKey    string
	Ordinal   int
	NeededJob IdentifierEvidence
}

type StepDeclarationRow struct {
	JobKey     string
	Ordinal    int
	Identifier IdentifierEvidence
}

type ActionOrWorkflowUseRow struct {
	Declarer sourcetext.Reference
	Kind     string
	Uses     string
	Start    sourcetext.Position
}

type EnvironmentEntryRow struct {
	Declarer      sourcetext.Reference
	Scope         string
	Name          string
	ScopeComplete bool
}

type PermissionGrantRow struct {
	Declarer   sourcetext.Reference
	Permission string
	Access     string
	Dynamic    bool
	Start      sourcetext.Position
}

type WorkflowRelations struct {
	JobDeclarations      []JobDeclarationRow
	JobNeedsEdges        []JobNeedsEdgeRow
	StepDeclarations     []StepDeclarationRow
	ActionAndWorkflowUse []ActionOrWorkflowUseRow
	EnvironmentEntries   []EnvironmentEntryRow
	PermissionGrants     []PermissionGrantRow
}

const AllPermissionsScope = "*"

func ExportWorkflowRelations(document *workflows.BoundDocument) WorkflowRelations {
	var relations WorkflowRelations
	workflow := document.Workflow()
	if !workflow.Present() {
		return relations
	}
	relations.PermissionGrants = appendPermissionGrants(relations.PermissionGrants, document.Reference(), workflow.Permissions)
	for _, jobKey := range slices.Sorted(maps.Keys(workflow.Workflow.Jobs)) {
		job, found := workflow.Job(jobKey)
		if !found {
			continue
		}
		identifier := identifierEvidence(job.ID, job.Reference())
		relations.JobDeclarations = append(relations.JobDeclarations, JobDeclarationRow{
			JobKey: jobKey, Identifier: identifier, DeclarationStart: sourcetext.ZeroIfNil(job.Pos),
		})
		for ordinal, needed := range job.Needs {
			relations.JobNeedsEdges = append(relations.JobNeedsEdges, JobNeedsEdgeRow{
				JobKey: jobKey, Ordinal: ordinal, NeededJob: identifierEvidence(needed, job.Reference()),
			})
		}
		ordinal := 0
		for step := range job.AllSteps() {
			if step.ID != nil {
				relations.StepDeclarations = append(relations.StepDeclarations, StepDeclarationRow{
					JobKey: jobKey, Ordinal: ordinal, Identifier: identifierEvidence(step.ID, step.Reference()),
				})
			}
			ordinal++
		}
		relations.PermissionGrants = appendPermissionGrants(relations.PermissionGrants, job.Reference(), job.Permissions)
	}
	mappingDeclarations, dependencies := document.Declarations()
	for _, dependency := range dependencies {
		relations.ActionAndWorkflowUse = append(relations.ActionAndWorkflowUse, ActionOrWorkflowUseRow{
			Declarer: dependency.Reference, Kind: dependency.Kind, Uses: dependency.Uses, Start: dependency.Start,
		})
	}
	for _, mapping := range mappingDeclarations {
		if !isEnvironmentScope(mapping.Scope) {
			continue
		}
		for _, entry := range mapping.Entries {
			relations.EnvironmentEntries = append(relations.EnvironmentEntries, EnvironmentEntryRow{
				Declarer: mapping.Reference, Scope: mapping.Scope, Name: entry.Name, ScopeComplete: mapping.Complete,
			})
		}
	}
	return relations
}

func identifierEvidence(value *definition.String, reference sourcetext.Reference) IdentifierEvidence {
	if value == nil {
		return IdentifierEvidence{Reference: reference}
	}
	return IdentifierEvidence{
		Text: value.Value, Present: true, Dynamic: value.ContainsExpression(),
		Start: sourcetext.ZeroIfNil(value.Pos), Reference: reference,
	}
}

func appendPermissionGrants(rows []PermissionGrantRow, declarer sourcetext.Reference, permissions *definition.Permissions) []PermissionGrantRow {
	if permissions == nil {
		return rows
	}
	if permissions.All != nil {
		rows = append(rows, permissionGrant(declarer, AllPermissionsScope, permissions.All))
	}
	for _, name := range slices.Sorted(maps.Keys(permissions.Scopes)) {
		scope := permissions.Scopes[name]
		if scope != nil {
			rows = append(rows, permissionGrant(declarer, name, scope.Value))
		}
	}
	return rows
}

func permissionGrant(declarer sourcetext.Reference, permission string, access *definition.String) PermissionGrantRow {
	start, _ := access.Position()
	return PermissionGrantRow{
		Declarer: declarer, Permission: permission, Access: access.Text(),
		Dynamic: access.ContainsExpression(), Start: start,
	}
}

func isEnvironmentScope(scope string) bool {
	return scope == "env" || strings.HasSuffix(scope, ".env")
}
