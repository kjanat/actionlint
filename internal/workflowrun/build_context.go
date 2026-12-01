package workflowrun

import (
	"errors"
	"path"
	"strconv"
	"strings"

	"github.com/moby/patternmatcher"
	"github.com/moby/patternmatcher/ignorefile"
)

func (r *run) buildContext(dir, file string) (string, error) {
	key := dir + "/" + file
	if cached := r.contexts[key]; cached != "" {
		return cached, nil
	}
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
	script.WriteString("mkdir -p " + dest + "; cd " + quote(dir) + "\n")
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
		target := path.Join(dest, p)
		script.WriteString("if [ -d " + quote(p) + " ] && [ ! -L " + quote(p) + " ]; then mkdir -p " + quote(target) + "; else mkdir -p " + quote(path.Dir(target)) + " && cp -a " + quote("./"+p) + " " + quote(target) + "; fi\n")
	}
	if err = r.system(script.String()); err != nil {
		return "", err
	}
	if r.contexts == nil {
		r.contexts = map[string]string{}
	}
	r.contexts[key] = dest
	return dest, nil
}
