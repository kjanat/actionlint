package security

import (
	"fmt"

	"actionlint.kjanat.dev/v2/internal/base/sourcetext"
	"actionlint.kjanat.dev/v2/internal/checking/define"
	"actionlint.kjanat.dev/v2/internal/checking/rules/reporting"
	"actionlint.kjanat.dev/v2/internal/model/rule"
	"actionlint.kjanat.dev/v2/internal/model/workflows"
	"actionlint.kjanat.dev/v2/internal/model/workflows/definition"
	"actionlint.kjanat.dev/v2/internal/model/workflows/schema"
)

var CredentialsRule = &define.Rule{
	Name:        "credentials",
	Description: "Detect hardcoded passwords in job and service containers",
	Category:    "security",
	Subcategory: "credentials",
	Recommended: true,
	Help:        "Store the password as a secret and use the secrets context.",
	Examples: []rule.Example{rule.WorkflowExample("",
		"    container:\n      image: ubuntu:latest\n      credentials:\n        username: user\n        password: plaintext\n",
		"    container:\n      image: ubuntu:latest\n      credentials:\n        username: user\n        password: ${{ secrets.REGISTRY_PASSWORD }}\n")},
	Checks: define.Fixed(define.Checks{Job: Credentials}),
}

type credentialsCheck struct{ reporting.Collector }

func Credentials(n workflows.BoundJob) []reporting.StepFinding {
	rule := &credentialsCheck{}

	if !n.Present() {
		return rule.Findings
	}
	rule.checkContainer("\"container\" section", n.Container)
	if n.Services != nil {
		if expression := n.Services.Expression; expression != nil {
			if value, known := expression.ConstantValue(); known {
				if services, ok := value.(map[string]any); ok {
					for name, container := range services {
						rule.checkContainerValue(fmt.Sprintf("%q service", name), container, expression.Pos)
					}
				}
			}
		}
		for _, s := range n.Services.Value {
			if s != nil {
				rule.checkContainer(fmt.Sprintf("%q service", s.Name.Text()), s.Container)
			}
		}
	}
	return rule.Findings
}

func (rule *credentialsCheck) checkContainer(where string, n *definition.Container) {
	if n == nil {
		return
	}
	if n.Expression != nil {
		if value, known := n.Expression.ConstantValue(); known {
			rule.checkContainerValue(where, value, n.Expression.Pos)
		}
		return
	}
	credentials := n.Credentials
	if credentials == nil {
		return
	}
	if credentials.Expression != nil {
		if value, known := credentials.Expression.ConstantValue(); known {
			rule.checkCredentialsValue(where, value, credentials.Expression.Pos)
		}
		return
	}
	rule.checkComplete(where, credentials)
	p := credentials.Password
	if p == nil {
		return
	}
	if value, known := p.ConstantValue(); known {
		rule.checkPasswordValue(where, value, p.Pos)
	} else if !p.IsExpressionAssigned() {
		rule.reportPassword(where, p.Pos)
	}
}

// The runner logs in to the registry only with a username and a password, and GitHub loads a
// container with only one of them.
// https://github.com/actions/runner/blob/34c96b712197f3952e87e3c45135824c8d3b96ab/src/Runner.Worker/ContainerOperationProvider.cs#L455
func (rule *credentialsCheck) checkComplete(where string, credentials *definition.Credentials) {
	if credentials.MappingPos == nil {
		return
	}
	suppliesValue := func(s *definition.String) bool { return s != nil && s.Value != "" }
	var present string
	switch username, password := suppliesValue(credentials.Username), suppliesValue(credentials.Password); {
	case username && !password:
		present = "a username"
	case password && !username:
		present = "a password"
	default:
		return
	}
	rule.Findings = append(rule.Findings, reporting.Warning("credentials", "incomplete-registry-credentials", credentials.MappingPos,
		"\"credentials\" section in %s gives only %s, so GitHub pulls the image anonymously. give both \"username\" and \"password\"", where, present))
}

func (rule *credentialsCheck) checkContainerValue(where string, value any, pos *sourcetext.Position) {
	if container, ok := value.(map[string]any); ok {
		rule.checkCredentialsValue(where, schema.Property(container, "credentials"), pos)
	}
}

func (rule *credentialsCheck) checkCredentialsValue(where string, value any, pos *sourcetext.Position) {
	if credentials, ok := value.(map[string]any); ok {
		rule.checkPasswordValue(where, schema.Property(credentials, "password"), pos)
	}
}

func (rule *credentialsCheck) checkPasswordValue(where string, value any, pos *sourcetext.Position) {
	// Known strings are data, including expression delimiters inside JSON.
	switch value := value.(type) {
	case string:
		if value == "" {
			return
		}
	case float64, bool:
	default:
		return
	}
	rule.reportPassword(where, pos)
}

func (rule *credentialsCheck) reportPassword(where string, pos *sourcetext.Position) {
	rule.Errorf(pos, "\"password\" section in %s should be specified via secrets. do not put password value directly", where)
}
