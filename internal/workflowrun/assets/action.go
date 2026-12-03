package assets

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"runtime"
	"strings"

	"actionlint.kjanat.dev/v2/internal/input/references/actions"
	gitrefs "github.com/kjanat/git-remote-refs/go"
	"golang.org/x/sync/errgroup"
)

const maxRepo = 96 << 20

var objectID = regexp.MustCompile("^[a-fA-F0-9]{40}$")

type Action struct {
	Directory, Manifest string
	Archive             []byte
	RepositoryRoot      string
}

func (s *Store) actionCached(ctx context.Context, key string, ref bool, fetch func() ([]byte, error)) ([]byte, error) {
	return s.cached(ctx, key, ref, func() ([]byte, error) {
		if s.ActionCache == nil {
			return fetch()
		}
		if !ref {
			if cached, err := s.ActionCache.Load(ctx, key); err == nil && cached != nil {
				return cached, nil
			}
		}
		b, err := fetch()
		if err == nil {
			// A full browser store can still use a freshly verified action.
			_ = s.ActionCache.Save(ctx, key, b)
			return b, nil
		}
		var status httpStatusError
		var network *url.Error
		transient := errors.As(err, &network) || errors.As(err, &status) && (status.rateLimited || status.code == http.StatusTooManyRequests || status.code >= http.StatusInternalServerError)
		if gitErr, ok := errors.AsType[*gitrefs.Error](err); ok {
			transient = gitErr.Status == http.StatusTooManyRequests || gitErr.Status >= http.StatusInternalServerError
		}
		if ref && transient && ctx.Err() == nil {
			if cached, readErr := s.ActionCache.Load(ctx, key); readErr == nil && objectID.Match(cached) {
				return cached, nil
			}
		}
		return nil, err
	})
}

func (s *Store) commit(ctx context.Context, r actions.Reference) (string, error) {
	if objectID.MatchString(r.Ref()) {
		return strings.ToLower(r.Ref()), nil
	}
	data, err := s.actionCached(ctx, "ref:"+r.Repository()+"@"+r.Ref(), true, func() ([]byte, error) {
		if runtime.GOOS == "js" && s.GitBaseURL == "" {
			// Static hosts without a Git relay need a CORS-enabled endpoint.
			uri := "https://api.github.com/repos/" + r.Repository() + "/commits/" + url.PathEscape(r.Ref())
			b, err := s.get(ctx, uri, "application/vnd.github+json", 4<<20)
			if err != nil {
				return nil, err
			}
			var commit struct{ SHA string }
			if err = json.Unmarshal(b, &commit); err != nil {
				return nil, err
			}
			if !objectID.MatchString(commit.SHA) {
				return nil, fmt.Errorf("invalid GitHub commit for %s", r.Ref())
			}
			return []byte(commit.SHA), nil
		}
		return s.gitCommit(ctx, r)
	})
	return string(data), err
}

func (s *Store) gitCommit(ctx context.Context, r actions.Reference) (_ []byte, err error) {
	base := s.GitBaseURL
	if base == "" {
		base = "https://github.com"
	}
	client := s.Client
	if client == nil {
		client = http.DefaultClient
	}
	git, err := gitrefs.NewWithOptions(ctx, client, gitrefs.ClientOptions{MaxResponseBytes: 16 << 20})
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, git.Close(context.WithoutCancel(ctx))) }()
	repo := strings.TrimRight(base, "/") + "/" + r.Repository() + ".git"
	resolved, err := git.Resolve(ctx, repo, r.Ref())
	if err != nil {
		return nil, err
	}
	match, ok := resolved.(*gitrefs.RefMatch)
	if !ok {
		return nil, fmt.Errorf("unknown ref %s@%s", r.Repository(), r.Ref())
	}
	if match.Name == "HEAD" || strings.HasPrefix(match.Name, "refs/heads/") {
		return []byte(match.Ref.OID), nil
	}
	target := match.Ref.Peeled
	if target == "" {
		target = match.Ref.OID
	}
	obj, err := git.GetObject(ctx, repo, target)
	if err != nil {
		return nil, err
	}
	if obj.Kind() != gitrefs.KindCommit {
		return nil, fmt.Errorf("%s@%s points to a Git %s", r.Repository(), r.Ref(), obj.Kind())
	}
	return []byte(target), nil
}

func (s *Store) Action(ctx context.Context, spec string) (Action, error) {
	r, err := actions.ParseReference("github.com", spec)
	if err != nil {
		return Action{}, err
	}
	id, err := s.commit(ctx, r)
	if err != nil {
		return Action{}, err
	}
	if !objectID.MatchString(id) {
		return Action{}, errors.New("invalid cached commit")
	}
	root := path.Join("/opt/actionlint/actions", r.Repository(), id)
	data, err := s.actionCached(ctx, "git-tree:"+r.Repository()+"@"+id, false, func() ([]byte, error) {
		if runtime.GOOS == "js" {
			return s.browserTree(ctx, r.Repository(), id)
		}
		b, err := s.get(ctx, "https://codeload.github.com/"+r.Repository()+"/tar.gz/"+id, "", maxRepo)
		if err != nil {
			return nil, err
		}
		gz, err := gzip.NewReader(bytes.NewReader(b))
		if err != nil {
			return nil, err
		}
		defer gz.Close()
		in := tar.NewReader(gz)
		var out bytes.Buffer
		w := tar.NewWriter(&out)
		for {
			h, err := in.Next()
			if err == io.EOF {
				break
			}
			if err != nil {
				return nil, err
			}
			_, name, _ := strings.Cut(strings.TrimSuffix(h.Name, "/"), "/")
			if name == "" {
				continue
			}
			if err := writeEntry(w, name, h.Typeflag, h.Mode, h.Linkname, h.Size, in); err != nil {
				return nil, err
			}
			if out.Len() > maxRepo {
				return nil, fmt.Errorf("action tree exceeds %d bytes", maxRepo)
			}
		}
		if err := w.Close(); err != nil {
			return nil, err
		}
		return out.Bytes(), nil
	})
	if err != nil {
		return Action{}, err
	}
	for _, name := range []string{"action.yml", "action.yaml", "Dockerfile"} {
		t := tar.NewReader(bytes.NewReader(data))
		for {
			h, err := t.Next()
			if err == io.EOF {
				break
			}
			if err != nil {
				return Action{}, err
			}
			if h.Name == path.Join(r.Directory(), name) && h.Typeflag == tar.TypeReg {
				if name == "Dockerfile" {
					return Action{path.Join(root, r.Directory()), DockerfileAction, data, root}, nil
				}
				if h.Size > 1<<20 {
					return Action{}, errors.New("action manifest too large")
				}
				m, err := io.ReadAll(t)
				return Action{path.Join(root, r.Directory()), string(m), data, root}, err
			}
		}
	}
	return Action{}, fmt.Errorf("no action manifest in %s", spec)
}

func writeEntry(w *tar.Writer, name string, kind byte, mode int64, link string, size int64, r io.Reader) error {
	if !fs.ValidPath(name) || name == "." || strings.ContainsAny(name, "\\\x00") || size < 0 || size > maxRepo {
		return fmt.Errorf("invalid action archive entry %q", name)
	}
	switch kind {
	case tar.TypeReg, tar.TypeDir:
	case tar.TypeSymlink:
		target := path.Clean(path.Join(path.Dir(name), link))
		if path.IsAbs(link) || target == ".." || strings.HasPrefix(target, "../") {
			return fmt.Errorf("invalid action symlink %q", name)
		}
	default:
		return fmt.Errorf("unsupported archive entry %s", name)
	}
	if err := w.WriteHeader(&tar.Header{Name: name, Typeflag: kind, Mode: mode & 0o777, Linkname: link, Size: size}); err != nil {
		return err
	}
	if kind == tar.TypeReg {
		_, err := io.CopyN(w, r, size)
		return err
	}
	return nil
}

func (s *Store) browserTree(ctx context.Context, repo, id string) ([]byte, error) {
	var tree struct {
		Truncated bool
		Tree      []struct {
			Path, Mode, Type, SHA string
			Size                  int64
		}
	}
	index, err := s.get(ctx, "https://api.github.com/repos/"+repo+"/git/trees/"+id+"?recursive=1", "", 12<<20)
	if err != nil {
		return nil, err
	}
	if err = json.Unmarshal(index, &tree); err != nil {
		return nil, err
	}
	if tree.Truncated || len(tree.Tree) > 32768 {
		return nil, errors.New("incomplete or oversized repository tree")
	}
	contents := make([][]byte, len(tree.Tree))
	var size int64
	for _, v := range tree.Tree {
		if v.Size < 0 || v.Size > maxRepo-size {
			return nil, errors.New("repository exceeds size limit")
		}
		size += v.Size
	}
	group, gctx := errgroup.WithContext(ctx)
	group.SetLimit(8)
	for i, v := range tree.Tree {
		if v.Type != "blob" {
			continue
		}
		group.Go(func() error {
			uri := url.URL{Scheme: "https", Host: "raw.githubusercontent.com", Path: "/" + repo + "/" + id + "/" + v.Path}
			b, err := s.get(gctx, uri.String(), "", v.Size)
			if err != nil {
				return err
			}
			hash := sha1.New()
			fmt.Fprintf(hash, "blob %d%c", len(b), 0)
			hash.Write(b)
			if hex.EncodeToString(hash.Sum(nil)) != v.SHA {
				return fmt.Errorf("git blob mismatch for %s", v.Path)
			}
			contents[i] = b
			return nil
		})
	}
	if err = group.Wait(); err != nil {
		return nil, err
	}
	var out bytes.Buffer
	w := tar.NewWriter(&out)
	for i, v := range tree.Tree {
		kind, mode, link := byte(tar.TypeReg), int64(0o644), ""
		data := contents[i]
		switch v.Mode {
		case "040000":
			kind, mode = tar.TypeDir, 0o755
		case "100755":
			mode = 0o755
		case "100644":
		case "120000":
			kind, link, data = tar.TypeSymlink, string(data), nil
		case "160000":
			continue
		default:
			return nil, fmt.Errorf("unknown Git mode %s", v.Mode)
		}
		if err := writeEntry(w, v.Path, kind, mode, link, int64(len(data)), bytes.NewReader(data)); err != nil {
			return nil, err
		}
	}
	if err := w.Close(); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

const DockerfileAction = "name: Dockerfile action\ndescription: Run the action Dockerfile\nruns:\n  using: docker\n  image: Dockerfile\n"
