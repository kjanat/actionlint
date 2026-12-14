module actionlint.kjanat.dev/v2

go 1.27.0

toolchain go1.27.5

require (
	github.com/bmatcuk/doublestar/v4 v4.10.7
	github.com/fatih/color v1.19.0
	github.com/go-viper/mapstructure/v2 v2.5.0
	github.com/google/go-cmp v0.7.0
	github.com/invopop/jsonschema v0.14.0
	github.com/itchyny/gojq v0.12.20
	github.com/kjanat/git-remote-refs/go v0.2.1-0.20261214202815-771cfcb843bf
	github.com/kjanat/go-modules v0.13.1
	github.com/kjanat/go-yaml/v4 v4.0.0-rc.7
	github.com/kjanat/wacogo v0.6.1
	github.com/kjanat/wazero v1.12.3
	github.com/mattn/go-colorable v0.1.16
	github.com/mattn/go-isatty v0.0.24
	github.com/mattn/go-runewidth v0.0.33
	github.com/mattn/go-shellwords v1.0.17
	github.com/opencontainers/go-digest v1.0.0
	github.com/opencontainers/image-spec v1.1.1
	github.com/oras-project/oras-go/v3 v3.1.0
	github.com/pelletier/go-toml/v2 v2.4.3
	github.com/robfig/cron/v3 v3.0.1
	github.com/santhosh-tekuri/jsonschema/v6 v6.0.3
	github.com/spf13/cobra v1.10.2
	github.com/spf13/pflag v1.1.0
	github.com/tidwall/jsonc v0.3.4
	github.com/yuin/goldmark/v2 v2.1.17
	golang.org/x/mod v0.44.0
	golang.org/x/net v0.65.0
	golang.org/x/sync v0.25.0
	golang.org/x/sys v0.51.0
	golang.org/x/text v0.45.0
	golang.org/x/tools v0.54.0
	mvdan.cc/sh/v3 v3.15.0
)

require (
	github.com/bahlo/generic-list-go v0.2.0 // indirect
	github.com/buger/jsonparser v1.6.1 // indirect
	github.com/clipperhouse/uax29/v2 v2.7.0 // indirect
	github.com/coreos/go-semver v0.3.1 // indirect
	github.com/docker/libtrust v0.0.0-20160708172513-aabc10ec26b7 // indirect
	github.com/inconshreveable/mousetrap v1.1.0 // indirect
	github.com/itchyny/timefmt-go v0.1.9 // indirect
	github.com/klauspost/compress v1.20.5 // indirect
	github.com/pb33f/go-yaml v0.2.0 // indirect
	github.com/pb33f/ordered-map/v2 v2.3.2 // indirect
	github.com/regclient/regclient v0.12.0 // indirect
	github.com/sirupsen/logrus v1.10.2 // indirect
	github.com/ulikunitz/xz v0.5.18 // indirect
	github.com/urfave/cli/v3 v3.14.0 // indirect
	go.bytecodealliance.org/cm v0.3.0 // indirect
	mvdan.cc/gofumpt v0.12.0 // indirect
)

tool (
	github.com/kjanat/go-modules/cmd/wit-bindgen-go
	github.com/kjanat/wacogo/cmd/wacogo-witgen
)

ignore (
	node_modules
	target
)
