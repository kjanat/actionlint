package security_test

import (
	"testing"

	"actionlint.kjanat.dev/v2/internal/checking/rules/security"
	"actionlint.kjanat.dev/v2/internal/development/tests/testutil/rulefixture"
)

func TestCredentialsWithOnlyOneOfUsernameAndPasswordAreAWarningAtTheMapping(t *testing.T) {
	t.Parallel()
	rulefixture.Require(t, security.CredentialsRule, `on: push
jobs:
  test:
    runs-on: ubuntu-latest
    container:
      image: ubuntu:latest
      credentials:
        username: octocat
    services:
      database:
        image: postgres:17
        credentials:
          password: ${{ secrets.REGISTRY_PASSWORD }}
      cache:
        image: redis:8
        credentials:
          username: octocat
          password: ${{ secrets.REGISTRY_PASSWORD }}
    steps:
      - run: echo
`,
		`8:9: warning: "credentials" section in "container" section gives only a username, so GitHub pulls the image anonymously. give both "username" and "password"`,
		`13:11: warning: "credentials" section in "database" service gives only a password, so GitHub pulls the image anonymously. give both "username" and "password"`,
	)
}

func TestCredentialsReportAHardcodedPasswordWithoutAUsername(t *testing.T) {
	t.Parallel()
	rulefixture.Require(t, security.CredentialsRule, `on: push
jobs:
  test:
    runs-on: ubuntu-latest
    container:
      image: ubuntu:latest
      credentials:
        password: hunter2
    steps:
      - run: echo
`,
		`8:9: warning: "credentials" section in "container" section gives only a password, so GitHub pulls the image anonymously. give both "username" and "password"`,
		`8:19: error: "password" section in "container" section should be specified via secrets. do not put password value directly`,
	)
}
