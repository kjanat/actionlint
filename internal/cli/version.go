package cli

import (
	"fmt"
	"io"
	"runtime"
	"runtime/debug"

	"actionlint.kjanat.dev/v2/internal/integrations/buildinfo"
	"actionlint.kjanat.dev/v2/internal/output"
)

func documentationRef(version string, info *debug.BuildInfo) string {
	return buildinfo.SourceRef(version, info)
}

type commandBuildInfo struct {
	Name          string `json:"name"`
	Version       string `json:"version"`
	InstalledFrom string `json:"installed_from"`
	GoVersion     string `json:"go_version"`
	OS            string `json:"os"`
	GOARCH        string `json:"goarch"`
}

func commandBuild() commandBuildInfo {
	name := "actionlint"
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Path != "" {
		name = info.Main.Path
	}
	return commandBuildInfo{name, buildinfo.Version(), buildinfo.InstalledFrom(), runtime.Version(), runtime.GOOS, runtime.GOARCH}
}

func (r versionRequest) write(out io.Writer) error {
	b := commandBuild()
	if r.JSON {
		return output.WriteJSONRecord(out, b)
	}
	if r.VersionNumberOnly {
		_, err := fmt.Fprintln(out, b.Version)
		return err
	}
	if !r.Legacy {
		_, err := fmt.Fprintf(out, "actionlint %s\nInstalled: %s\nBuild: %s, %s/%s\n", b.Version, b.InstalledFrom, b.GoVersion, b.OS, b.GOARCH)
		return err
	}
	_, err := fmt.Fprintf(out, "%s %s\n%s\nbuilt with %s compiler for %s/%s\n", b.Name, b.Version, b.InstalledFrom, b.GoVersion, b.OS, b.GOARCH)
	return err
}
