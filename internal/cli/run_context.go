package cli

import (
	"fmt"
	"io"
	"strconv"
	"strings"

	"actionlint.kjanat.dev/v2/internal/assembly"
	"actionlint.kjanat.dev/v2/internal/results/report"
)

const shortDigestLength = 12

func writeRunContext(w io.Writer, run assembly.RunContext) error {
	var lines []string
	add := func(format string, args ...any) { lines = append(lines, fmt.Sprintf(format, args...)) }

	for _, repository := range run.Repositories {
		switch repository.Kind {
		case assembly.NoRepository:
			add("repository: none")
		case assembly.UnreadableRepository:
			add("repository: %s (unreadable: %s)", repository.Root, repository.ReadError)
		case assembly.ReadRepository:
			head := "no commits"
			if repository.Worktree.Head != "" {
				head = "HEAD " + shortDigest(repository.Worktree.Head)
			}
			tree := "clean"
			if repository.Worktree.Dirty() {
				tree = fmt.Sprintf("dirty, %d changed paths", len(repository.Worktree.Changes))
			}
			add("repository: %s at %s (%s)", repository.Root, head, tree)
			for _, path := range repository.ChangedFiles {
				add("  uncommitted linted file: %s", path)
			}
		}
	}
	for _, file := range run.Files {
		add("file: %s %s", file.Path, digestText(file.Digest))
	}

	if len(run.Configurations) == 0 {
		add("config: none, defaults")
	}
	for _, configuration := range run.Configurations {
		project := ""
		if configuration.Project != "" {
			project = " for project " + configuration.Project
		}
		if configuration.File == "" {
			add("config: none, defaults%s", project)
		} else {
			add("config: %s%s", configuration.File, project)
		}
		for _, file := range configuration.Files {
			add("  config file: %s %s", file.Path, digestText(file.Digest))
		}
		if len(configuration.Overrides) != 0 {
			add("  config overrides: %s", strings.Join(configuration.Overrides, ", "))
		}
		for _, setting := range configuration.Settings {
			add("  setting: %s = %s (%s)", setting.Pointer, setting.Value, setting.Origin)
		}
	}

	if len(run.Ignores) == 0 {
		add("ignore: none")
	}
	for _, entry := range run.Ignores {
		if entry.Location == "" {
			add("ignore: %s %s", entry.Source, entry.Value)
		} else {
			add("ignore: %s %s (%s)", entry.Source, entry.Value, entry.Location)
		}
	}

	for _, provider := range run.Providers {
		add("%s", providerText(provider))
	}

	network := run.Network
	access := "online"
	if network.Offline {
		access = "offline"
	}
	token := "none"
	if network.GitHubToken != "" {
		token = "from " + network.GitHubToken
	}
	cache := network.CacheDirectory
	if cache == "" {
		cache = "none"
	}
	add("network: %s", access)
	add("GitHub token: %s", token)
	add("cache: %s", cache)
	add("network requests: %d", network.Requests)
	add("failed network requests: %d", network.Failures)
	for _, failed := range network.FailedRequests {
		add("  %d %s from %s (%s, %s)", failed.Count, failed.Cause, failed.Host, failed.RequestKind, failed.Purpose)
	}
	add("metadata cache hits: %d", network.MetadataCacheHits)
	add("metadata cache misses: %d", network.MetadataCacheMisses)
	add("resolver cache hits: %d", network.ResolverCacheHits)
	unavailable := 0
	reasons := make([]string, 0, len(network.MetadataUnavailable))
	for _, reason := range network.MetadataUnavailable {
		unavailable += reason.Count
		reasons = append(reasons, reason.Reason+" "+strconv.Itoa(reason.Count))
	}
	if unavailable == 0 {
		add("remote metadata: %d available", network.MetadataAvailable)
	} else {
		add("remote metadata: %d available, %d unavailable (%s)", network.MetadataAvailable, unavailable, strings.Join(reasons, ", "))
	}

	experimental := "unset"
	if run.Flags.Experimental != nil {
		experimental = strconv.FormatBool(*run.Flags.Experimental)
	} else if len(run.Flags.EffectiveExperimental) != 0 {
		effective := make([]string, 0, len(run.Flags.EffectiveExperimental))
		for _, setting := range run.Flags.EffectiveExperimental {
			text := strconv.FormatBool(setting.Value)
			if setting.Configured {
				text += " from lint.experimental"
			}
			effective = append(effective, text)
		}
		experimental += " (effective " + strings.Join(effective, ", ") + ")"
	}
	add("strict: %t", run.Flags.Strict)
	add("experimental: %s", experimental)
	add("no-ignore: %t", run.Flags.NoIgnore)
	add("rules run: %d", run.RulesRun)
	for _, group := range run.RuleSelections {
		add("rules at %s from %s (%s): %s", group.Level, group.Source, group.Maturity, strings.Join(group.Rules, ", "))
	}
	for _, rule := range run.Rules {
		if rule.AddedDuringSuppressionEvaluation == 0 {
			add("rule %s: %d collected, %d reported", rule.Rule, rule.Collected, rule.Reported)
		} else {
			add("rule %s: %d collected, %d added during suppression evaluation, %d reported", rule.Rule, rule.Collected, rule.AddedDuringSuppressionEvaluation, rule.Reported)
		}
	}

	var text strings.Builder
	for _, line := range lines {
		text.WriteString("verbose: ")
		text.WriteString(line)
		text.WriteByte('\n')
	}
	_, err := io.WriteString(w, text.String())
	return err
}

func shortDigest(digest string) string {
	if len(digest) > shortDigestLength {
		return digest[:shortDigestLength]
	}
	return digest
}

func digestText(digest string) string {
	if digest == "" {
		return "(not hashed)"
	}
	return "sha256:" + shortDigest(digest)
}

func providerText(provider report.ProviderStatus) string {
	text := string(provider.Kind) + ": " + provider.Name
	if provider.Version != "" {
		text += " " + provider.Version
	}
	if provider.Digest != "" {
		text += " sha256:" + shortDigest(provider.Digest)
	}
	if provider.OnDemand {
		text += " on demand"
	}
	if provider.Inactive != "" {
		text += " inactive (" + provider.Inactive + ")"
	} else {
		text += " active"
	}
	if len(provider.Incomplete) != 0 {
		text += "; incomplete checks: " + strings.Join(provider.Incomplete, "; ")
	}
	return text
}
