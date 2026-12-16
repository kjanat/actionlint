package configuration

import (
	"encoding/json"
	"errors"
	"fmt"
	"iter"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"actionlint.kjanat.dev/v2/internal/input/configuration/configdecode"
	"actionlint.kjanat.dev/v2/internal/input/configuration/ruleconfig"
	"actionlint.kjanat.dev/v2/internal/model/rule"
	"actionlint.kjanat.dev/v2/internal/model/toolsettings"
)

func presetLevel(p ruleconfig.Preset, d rule.Declaration, fallback ruleconfig.Level) ruleconfig.Level {
	switch p {
	case "none":
		return "off"
	case "all":
		if !d.Experimental() {
			return "on"
		}
		return "off"
	case "recommended":
		if d.Recommended && !d.Experimental() {
			return defaultLevel(d)
		}
		return "off"
	default:
		return fallback
	}
}

func defaultLevel(d rule.Declaration) ruleconfig.Level {
	if d.DefaultLevel != "" {
		return ruleconfig.Level(d.DefaultLevel)
	}
	return "on"
}

func (ruleSet RuleSet) SettingFor(cfg *Config, d rule.Declaration, p Presets, selected bool) ruleconfig.Setting {
	setting, _, _ := ruleSet.settingFor(cfg, d, p, selected)
	return setting
}

func (ruleSet RuleSet) settingFor(cfg *Config, d rule.Declaration, p Presets, selected bool) (ruleconfig.Setting, bool, string) {
	experimentalSource := "--experimental"
	if p.Experimental == nil && cfg != nil {
		p.Experimental = cfg.Lint.Experimental
		experimentalSource = "lint.experimental"
	}
	level := defaultLevel(d)
	source := "default"
	fixed := false
	if d.Experimental() || !d.Recommended && !selected {
		level = "off"
	}
	if policy, projected := policySettings[d.Policy]; projected && policy.enabled != nil {
		level = "off"
		if policy.enabled(cfg) {
			level = "on"
		}
		source = "policy." + d.Policy
	}
	var rules LintRulesConfig
	if cfg != nil {
		rules = cfg.Lint.Rules
	}
	if rules.Preset.Valid() {
		level = presetLevel(rules.Preset, d, level)
		source = "lint.rules.preset=" + string(rules.Preset)
	}
	if p.Strict && !d.Experimental() && d.Category != "conventions" {
		level = "on"
		source = "--strict"
		if d.DefaultLevel != "" {
			level = "error"
			fixed = true
		}
	}
	if p.Experimental != nil && *p.Experimental && d.Experimental() {
		level = "on"
		source = experimentalSource + "=true"
		fixed = false
	}
	type labeledGroup struct {
		path  string
		group ruleconfig.Group
	}
	groups := []labeledGroup{}
	legacyCategory := ruleSet.LegacyGroup(d.Name)
	if legacy, removed := rules.LegacyGroups()[legacyCategory]; removed {
		groups = append(groups, labeledGroup{"lint.rules." + legacyCategory, legacy})
	} else if legacyCategory != d.Category {
		legacy := rules.Groups()[legacyCategory]
		if _, explicit := ruleSet.canonicalSetting(legacy, d.Name); explicit {
			groups = append(groups, labeledGroup{"lint.rules." + legacyCategory, legacy})
		}
	}
	if selected {
		groups = append(groups, labeledGroup{"lint.rules.plugins", rules.Plugins})
	}
	if d.Experimental() {
		if rules.Nursery.Preset() == "all" {
			level = "on"
			source = "lint.rules.nursery.preset=all"
		}
		if legacyLevel := rules.Nursery.Level(); legacyLevel != "" && legacyLevel != "default" {
			level = legacyLevel
			source = "lint.rules.nursery.level=" + string(legacyLevel)
		}
		groups = append(groups, labeledGroup{"lint.rules.nursery", rules.Nursery})
	}
	groups = append(groups, labeledGroup{"lint.rules." + d.Category, rules.Groups()[d.Category]})
	var explicit ruleconfig.Setting
	var explicitLevel ruleconfig.Level
	explicitSource := ""
	for _, labeled := range groups {
		group := labeled.group
		if !d.Experimental() {
			if group.Preset().Valid() {
				level = presetLevel(group.Preset(), d, level)
				source = labeled.path + ".preset=" + string(group.Preset())
				fixed = false
			}
		} else if group.Preset() == "none" {
			level = "off"
			source = labeled.path + ".preset=none"
		}
		if group.Level() != "" && group.Level() != "default" && (!d.Experimental() || level != "off" || group.Level() == "off") {
			level = group.Level()
			source = labeled.path + ".level=" + string(group.Level())
			fixed = level == "warn" || level == "info" || level == "error"
		}
		if setting, found := ruleSet.canonicalSetting(group, d.Name); found {
			explicit = setting
			if setting.Level() != "" && setting.Level() != "default" {
				explicitLevel = setting.Level()
				explicitSource = labeled.path + "." + d.Name
			}
		}
	}
	if explicitLevel != "" {
		level = explicitLevel
		source = explicitSource
		fixed = level == "warn" || level == "info" || level == "error"
	}
	if d.Experimental() && p.Experimental != nil && !*p.Experimental {
		level = "off"
		source = experimentalSource + "=false"
	}
	if ruleSet.disabled(rules.Disable, d.Name) {
		level = "off"
		source = "lint.rules.disable"
	}
	if cfg != nil && cfg.Lint.Enabled != nil && !*cfg.Lint.Enabled {
		level = "off"
		source = "lint.enabled=false"
	}
	if level == "on" {
		level = defaultLevel(d)
	}
	return explicit.WithLevel(level), fixed, source
}

func (ruleSet RuleSet) FixedDiagnosticLevel(cfg *Config, name string) (ruleconfig.Level, bool) {
	name = ruleSet.ResolveAlias(name)
	if cfg != nil {
		if level, ok := cfg.Lint.Rules.ResolvedLevel(name); ok {
			return level, cfg.Lint.Rules.resolvedFixed[name]
		}
	}
	if descriptor, ok := ruleSet.FindRule(name); ok {
		setting, fixed, _ := ruleSet.settingFor(cfg, descriptor, Presets{}, false)
		return setting.Level(), fixed
	}
	return "on", false
}

type RuleSelection struct {
	Level  ruleconfig.Level
	Source string
}

func (ruleSet RuleSet) Selection(cfg *Config, name string) RuleSelection {
	name = ruleSet.ResolveAlias(name)
	if cfg != nil {
		if cfg.Lint.Enabled != nil && !*cfg.Lint.Enabled {
			return RuleSelection{Level: "off", Source: "lint.enabled=false"}
		}
		if ruleSet.disabled(cfg.Lint.Rules.Disable, name) {
			return RuleSelection{Level: "off", Source: "lint.rules.disable"}
		}
		if level, ok := cfg.Lint.Rules.ResolvedLevel(name); ok {
			return RuleSelection{Level: level, Source: cfg.Lint.Rules.resolvedSources[name]}
		}
	}
	if descriptor, ok := ruleSet.FindRule(name); ok {
		setting, _, source := ruleSet.settingFor(cfg, descriptor, Presets{}, ruleSet.registered[name])
		return RuleSelection{Level: setting.Level(), Source: source}
	}
	return RuleSelection{Level: "on", Source: "default"}
}

func (ruleSet RuleSet) DiagnosticLevel(cfg *Config, name string) ruleconfig.Level {
	name = ruleSet.ResolveAlias(name)
	if cfg != nil {
		if cfg.Lint.Enabled != nil && !*cfg.Lint.Enabled || ruleSet.disabled(cfg.Lint.Rules.Disable, name) {
			return "off"
		}
		if level, ok := cfg.Lint.Rules.ResolvedLevel(name); ok {
			return level
		}
	}
	if d, ok := ruleSet.FindRule(name); ok {
		return ruleSet.SettingFor(cfg, d, Presets{}, false).Level()
	}
	return "on"
}

func (ruleSet RuleSet) ResolveRules(p Presets, config *Config, descriptors ...rule.Descriptor) (*Config, error) {
	registrations := make([]RuleRegistration, len(descriptors))
	for i, descriptor := range descriptors {
		registrations[i] = RuleRegistration{Declaration: rule.Declaration{Descriptor: descriptor}}
	}
	return ruleSet.ResolveRegisteredRules(p, config, registrations...)
}

type RuleRegistration struct {
	ToolSettings *toolsettings.Spec
	// Declaration's Options constructor is ignored. Registered rules decode
	// options as JSON.
	Declaration  rule.Declaration
	ReplacesTool string
	Options      json.RawMessage
}

func (ruleSet RuleSet) ResolveRegisteredRules(p Presets, config *Config, registrations ...RuleRegistration) (*Config, error) {
	if config == nil && !p.Strict && p.Experimental == nil && len(registrations) == 0 {
		return nil, nil
	}
	registered, err := ruleSet.WithRegisteredRules(registrations...)
	if err != nil {
		return nil, err
	}
	return registered.resolveSettings(p, config)
}

func (ruleSet RuleSet) ResolveSettings(p Presets, config *Config) (*Config, error) {
	if config == nil && !p.Strict && p.Experimental == nil && len(ruleSet.registered) == 0 {
		return nil, nil
	}
	return ruleSet.resolveSettings(p, config)
}

func (ruleSet RuleSet) resolveSettings(p Presets, config *Config) (*Config, error) {
	next := Config{}
	if config != nil {
		next = *config
	}
	resolved := make(map[string]ruleconfig.Level)
	next.Lint.Rules.SetResolved(resolved)
	next.Lint.Rules.resolvedFixed = make(map[string]bool)
	next.Lint.Rules.resolvedSources = make(map[string]string)
	next.Lint.Rules.boundSettings = make(map[string]boundSetting)
	next.Lint.Rules.ruleSet = ruleSet
	descriptors := ruleSet.Rules()
	seen := ruleSet.registered
	if err := ruleSet.bindSettings(&next, descriptors, seen, ruleSet.optionOverrides); err != nil {
		return nil, err
	}
	for _, d := range descriptors {
		setting, fixed, source := ruleSet.settingFor(config, d, p, seen[d.Name])
		resolved[d.Name] = setting.Level()
		next.Lint.Rules.resolvedFixed[d.Name] = fixed
		next.Lint.Rules.resolvedSources[d.Name] = source
		next.Lint.Rules.boundSettings[d.Name] = boundSetting{Setting: setting}
		if policy, projected := policySettings[d.Policy]; projected {
			policy.configure(&next, setting)
		}
	}
	return &next, nil
}

func (ruleSet RuleSet) WithRegisteredRules(registrations ...RuleRegistration) (RuleSet, error) {
	providers := maps.Clone(ruleSet.providers)
	if providers == nil {
		providers = map[string]toolProvider{}
	}
	descriptors := ruleSet.Rules()
	seen := maps.Clone(ruleSet.registered)
	if seen == nil {
		seen = map[string]bool{}
	}
	optionOverrides := maps.Clone(ruleSet.optionOverrides)
	if optionOverrides == nil {
		optionOverrides = map[string]json.RawMessage{}
	}
	for _, registration := range registrations {
		declaration := registration.Declaration
		descriptor := declaration.Descriptor
		switch declaration.Scope {
		case rule.CallerConfiguration, rule.SourceConfiguration, rule.CompositeConfiguration:
		default:
			return RuleSet{}, fmt.Errorf("rule %q declares invalid configuration scope %d", descriptor.Name, declaration.Scope)
		}
		if descriptor.Name == "" || strings.TrimSpace(descriptor.Name) != descriptor.Name || strings.ContainsAny(descriptor.Name, " \t\r\n") {
			return RuleSet{}, fmt.Errorf("invalid rule name %q", descriptor.Name)
		}
		if canonical := ruleSet.ResolveAlias(descriptor.Name); canonical != descriptor.Name {
			return RuleSet{}, fmt.Errorf("registered rule %q conflicts with existing alias for %q", descriptor.Name, canonical)
		}
		if seen[descriptor.Name] {
			return RuleSet{}, fmt.Errorf("duplicate registered rule %q", descriptor.Name)
		}
		seen[descriptor.Name] = true
		if registration.ToolSettings != nil {
			provider, err := compileToolProvider(*registration.ToolSettings)
			if err != nil {
				return RuleSet{}, fmt.Errorf("tool %q: %w", descriptor.Name, err)
			}
			provider.scope = declaration.Scope
			providers[descriptor.Name] = provider
		}
		if len(registration.Options) != 0 {
			optionOverrides[descriptor.Name] = slices.Clone(registration.Options)
		}
		if !rule.ValidCategory(descriptor.Category) {
			return RuleSet{}, fmt.Errorf("rule %q has invalid category %q; expected one of %s", descriptor.Name, descriptor.Category, strings.Join(rule.Categories(), ", "))
		}
		if !rule.ValidMaturity(descriptor.Maturity) {
			return RuleSet{}, fmt.Errorf("rule %q has invalid maturity %q", descriptor.Name, descriptor.Maturity)
		}
		if descriptor.DefaultLevel != "" && !ruleconfig.Level(descriptor.DefaultLevel).Valid() {
			return RuleSet{}, fmt.Errorf("rule %q declares invalid default level %q", descriptor.Name, descriptor.DefaultLevel)
		}
		if len(descriptor.OptionsSchema) > 0 {
			if _, err := toolsettings.Compile(descriptor.OptionsSchema); err != nil {
				return RuleSet{}, fmt.Errorf("options schema for rule %q: %w", descriptor.Name, err)
			}
		}
		if len(registration.Options) != 0 {
			if err := validateOptionsJSON(rule.Declaration{Descriptor: descriptor}, registration.Options); err != nil {
				return RuleSet{}, configdecode.Context(fmt.Sprintf("options for rule %q", descriptor.Name), err)
			}
		}
		replaced := false
		for i := range descriptors {
			if descriptors[i].Name == descriptor.Name {
				_, bundled := toolProviders()[descriptor.Name]
				if !bundled || registration.ReplacesTool == "" || registration.ReplacesTool != descriptor.Name {
					return RuleSet{}, fmt.Errorf("registered rule %q conflicts with existing rule from provider %q", descriptor.Name, descriptors[i].Provider)
				}
				descriptors[i].Descriptor = descriptor
				descriptors[i].Scope = declaration.Scope
				descriptors[i].SupportsActions = declaration.SupportsActions
				replaced = true
				break
			}
		}
		if replaced {
			continue
		}
		declaration.Options = func() any { return new(map[string]any) }
		descriptors = append(descriptors, declaration)
	}
	metadata := make([]rule.Descriptor, len(descriptors))
	for i, descriptor := range descriptors {
		metadata[i] = descriptor.Descriptor
	}
	names, err := rule.NewNames(metadata)
	if err != nil {
		return RuleSet{}, err
	}
	return RuleSet{entries: descriptors, names: names, registered: seen, optionOverrides: optionOverrides, providers: providers}, nil
}

func (ruleSet RuleSet) bindSettings(config *Config, descriptors []rule.Declaration, registered map[string]bool, optionOverrides map[string]json.RawMessage) error {
	// Binding writes name indexes into policies and override lint structs.
	// Detach those structs from configurations shared by workflow checks.
	if policy := config.Policy.DisallowSuppressions; policy != nil {
		copied := *policy
		config.Policy.DisallowSuppressions = &copied
	}
	config.Overrides = slices.Clone(config.Overrides)
	for i := range config.Overrides {
		if lint := config.Overrides[i].Lint; lint != nil {
			copied := *lint
			config.Overrides[i].Lint = &copied
		}
	}
	for _, source := range config.Lint.Rules.bindingSources {
		settings := Config{Lint: LintConfig{Rules: source.rules}}
		if err := ruleSet.bindSettings(&settings, descriptors, registered, optionOverrides); err != nil {
			for _, v := range slices.Backward(source.prefix) {
				err = configdecode.At(v, err)
			}
			err = sourceError(err, source.inputs)
			if source.origin == "" {
				return err
			}
			return fmt.Errorf("config source %q: %w", source.origin, err)
		}
	}
	index := make(map[string]rule.Declaration, len(descriptors))
	categories := make(map[string]string, len(descriptors))
	for _, descriptor := range descriptors {
		index[descriptor.Name] = descriptor
		categories[descriptor.Name] = descriptor.Category
	}
	names := make([]string, 0, len(registered))
	for name := range registered {
		names = append(names, name)
	}
	if err := ruleSet.ValidateRuleNames(config, names...); err != nil {
		return err
	}
	config.Lint.Rules.boundCategories = categories
	lints := []*LintConfig{&config.Lint}
	for _, override := range config.Overrides {
		if override.Lint != nil {
			lints = append(lints, override.Lint)
		}
	}
	for _, lint := range lints {
		if lint.Rules.Preset != "" && !lint.Rules.Preset.Valid() {
			return fmt.Errorf("invalid rule preset %q", lint.Rules.Preset)
		}
		groups := lint.Rules.Groups()
		maps.Copy(groups, lint.Rules.LegacyGroups())
		for category, group := range groups {
			if group.Level() != "" && !group.Level().Valid() {
				return fmt.Errorf("invalid level %q in lint.rules.%s", group.Level(), category)
			}
			if group.Preset() != "" && !group.Preset().Valid() {
				return fmt.Errorf("invalid preset %q in lint.rules.%s", group.Preset(), category)
			}
			if err := validateRuleAliases(ruleSet, category, group.Rules()); err != nil {
				return err
			}
			for spelling, setting := range group.Rules() {
				name := ruleSet.ResolveAlias(spelling)
				descriptor, known := index[name]
				if !known {
					if err := rule.SplitRuleError(name); err != nil {
						return fmt.Errorf("lint.rules.%s: %s", category, err.Error())
					}
					return fmt.Errorf("unknown rule %q in lint.rules.%s", name, category)
				}
				valid := category == descriptor.Category || category == ruleSet.LegacyGroup(name)
				switch category {
				case "plugins":
					valid = registered[name]
				case "external":
					_, valid = toolProviders()[name]
				case "nursery":
					valid = descriptor.Experimental()
				}
				if !valid {
					return fmt.Errorf("rule %q belongs in lint.rules.%s, not lint.rules.%s", name, descriptor.Category, category)
				}
				if setting.Level() != "" && !setting.Level().Valid() {
					return fmt.Errorf("invalid rule level %q for %q", setting.Level(), name)
				}
				if _, overridden := optionOverrides[name]; overridden {
					continue
				}
				_, bundled := toolProviders()[name]
				if registered[name] || bundled && len(descriptor.OptionsSchema) > 0 {
					if err := validateRegisteredOptions(descriptor, setting); err != nil {
						return fmt.Errorf("options for rule %q: %w", name, err)
					}
				} else if err := validateOptions(descriptor, setting); err != nil {
					return fmt.Errorf("options for rule %q: %w", name, err)
				}
			}
		}
	}
	return nil
}

func validateRuleAliases[V any](ruleSet RuleSet, category string, settings iter.Seq2[string, V]) error {
	names := map[string]string{}
	for spelling := range settings {
		name := ruleSet.ResolveAlias(spelling)
		if previous, duplicate := names[name]; duplicate {
			return fmt.Errorf("duplicate rule aliases %q and %q in lint.rules.%s", previous, spelling, category)
		}
		names[name] = spelling
	}
	return nil
}

func (ruleSet RuleSet) disabled(names []string, name string) bool {
	return slices.ContainsFunc(names, func(disabled string) bool { return ruleSet.ResolveAlias(disabled) == name })
}

func validateRegisteredOptions(descriptor rule.Declaration, setting ruleconfig.Setting) error {
	if !setting.HasOptions() {
		return nil
	}
	var options map[string]any
	if _, err := setting.LoadOptions(&options); err != nil {
		return err
	}
	document, err := json.Marshal(options)
	if err != nil {
		return err
	}
	return validateOptionsJSON(descriptor, document)
}

func validateOptionsJSON(descriptor rule.Declaration, document json.RawMessage) error {
	if !json.Valid(document) {
		return errors.New("invalid options JSON")
	}
	if len(descriptor.OptionsSchema) == 0 {
		return nil
	}
	schema, err := toolsettings.Compile(descriptor.OptionsSchema)
	if err != nil {
		return err
	}
	return schemaBindingError(schema.Validate(document))
}

func (ruleSet RuleSet) ForDocument(config *Config, path, root string) (*Config, error) {
	if filepath.Base(path) == "action.yml" || filepath.Base(path) == "action.yaml" {
		return ruleSet.ForAction(config, path, root)
	}
	return ruleSet.ForFile(config, path, root)
}
