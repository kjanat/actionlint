package workflowrun

import (
	"errors"
	"fmt"
	"path"
	"strconv"
	"strings"

	"github.com/moby/patternmatcher"
	"github.com/moby/patternmatcher/ignorefile"
)

func (r *run) buildContext(dir, file string) (string, error) {
	text, err := r.guestText("if [ -f " + quote(path.Join(dir, file+".dockerignore")) + " ]; then cat " + quote(path.Join(dir, file+".dockerignore")) + "; elif [ -f " + quote(path.Join(dir, ".dockerignore")) + " ]; then cat " + quote(path.Join(dir, ".dockerignore")) + "; fi")
	if err != nil {
		return "", err
	}
	if text == "" {
		return dir, nil
	}
	patterns, err := ignorefile.ReadAll(strings.NewReader(text))
	if err != nil {
		return "", err
	}
	m, err := patternmatcher.New(patterns)
	if err != nil {
		return "", err
	}
	paths, err := r.guestText("cd " + quote(dir) + "; find . -print0")
	if err != nil {
		return "", err
	}
	if !strings.HasSuffix(paths, "\x00") {
		return "", errors.New("incomplete Docker build context")
	}
	dest := engine + "/contexts/" + strconv.Itoa(r.containerCount)
	var script strings.Builder
	setup := "set -e\ncd " + quote(dir) + "\n"
	script.WriteString(setup)
	fmt.Fprintf(&script, "mkdir -p %s\n", dest)
	for p := range strings.SplitSeq(paths, "\x00") {
		if p == "" || p == "." {
			continue
		}
		p = strings.TrimPrefix(p, "./")
		ignore, e := m.MatchesOrParentMatches(p)
		if e != nil {
			return "", e
		}
		if ignore {
			continue
		}
		if script.Len() >= 32<<10 {
			if err := r.system(script.String()); err != nil {
				return "", err
			}
			script.Reset()
			script.WriteString(setup)
		}
		target := path.Join(dest, p)
		fmt.Fprintf(&script, "if [ -d %[1]s ] && [ ! -L %[1]s ]; then mkdir -p %[2]s; else mkdir -p %[3]s && cp -a %[4]s %[2]s; fi\n",
			quote(p), quote(target), quote(path.Dir(target)), quote("./"+p))
	}
	if err = r.system(script.String()); err != nil {
		return "", err
	}
	return dest, nil
}
