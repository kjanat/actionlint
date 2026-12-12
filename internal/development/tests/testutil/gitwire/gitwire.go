// Package gitwire writes Git smart HTTP protocol responses for test fixtures.
package gitwire

import (
	"bytes"
	"compress/zlib"
	"crypto/sha1"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
)

const ContentType = "application/x-git-upload-pack-advertisement"

type Ref struct {
	Name, Object, Peeled string
}

func RefAdvertisement(head, symref string, refs ...Ref) []byte {
	var out strings.Builder
	packet(&out, "# service=git-upload-pack\n")
	out.WriteString("0000")
	capabilities := "multi_ack side-band-64k object-format=sha1 agent=git/github-fixture"
	if symref != "" {
		capabilities = "symref=HEAD:" + symref + " " + capabilities
	}
	if head == "" {
		packet(&out, strings.Repeat("0", 40)+" capabilities^{}\x00"+capabilities+"\n")
	} else {
		packet(&out, head+" HEAD\x00"+capabilities+"\n")
	}
	for _, ref := range refs {
		packet(&out, ref.Object+" "+ref.Name+"\n")
		if ref.Peeled != "" {
			packet(&out, ref.Peeled+" "+ref.Name+"^{}\n")
		}
	}
	out.WriteString("0000")
	return []byte(out.String())
}

func packet(out *strings.Builder, payload string) {
	fmt.Fprintf(out, "%04x%s", len(payload)+4, payload)
}

const ResultContentType = "application/x-git-upload-pack-result"

type Object struct {
	ID, Kind string
	Raw      []byte
}

func newObject(kind string, raw []byte) Object {
	hash := sha1.New()
	fmt.Fprintf(hash, "%s %d\x00", kind, len(raw))
	hash.Write(raw)
	return Object{ID: hex.EncodeToString(hash.Sum(nil)), Kind: kind, Raw: raw}
}

func Blob(content string) Object { return newObject("blob", []byte(content)) }

type TreeEntry struct {
	Mode, Name string
	Object     Object
}

func Tree(entries ...TreeEntry) Object {
	sorted := slices.Clone(entries)
	slices.SortFunc(sorted, func(a, b TreeEntry) int { return strings.Compare(a.Name, b.Name) })
	var raw []byte
	for _, entry := range sorted {
		id, err := hex.DecodeString(entry.Object.ID)
		if err != nil {
			panic(err)
		}
		raw = append(raw, entry.Mode+" "+entry.Name+"\x00"...)
		raw = append(raw, id...)
	}
	return newObject("tree", raw)
}

const fixtureSignature = "Fixture <fixture@example.test> 0 +0000"

func Commit(tree Object, message string) Object {
	return newObject("commit", []byte("tree "+tree.ID+"\nauthor "+fixtureSignature+"\ncommitter "+fixtureSignature+"\n\n"+message+"\n"))
}

func Tag(target Object, name string) Object {
	return newObject("tag", []byte("object "+target.ID+"\ntype "+target.Kind+"\ntag "+name+"\ntagger "+fixtureSignature+"\n\n"+name+"\n"))
}

// Repository answers Git protocol version 2 discovery, ls-refs and fetch requests.
type Repository struct {
	Head, Symref string
	Refs         []Ref
	Objects      []Object
}

func (r Repository) Respond(request *http.Request) (contentType string, body []byte, err error) {
	if request.Method == http.MethodGet {
		var out strings.Builder
		packet(&out, "# service=git-upload-pack\n")
		out.WriteString("0000")
		for _, line := range []string{"version 2", "agent=git/github-fixture", "ls-refs=unborn", "fetch=shallow wait-for-done filter", "object-format=sha1"} {
			packet(&out, line+"\n")
		}
		out.WriteString("0000")
		return ContentType, []byte(out.String()), nil
	}
	posted, err := io.ReadAll(request.Body)
	if err != nil {
		return "", nil, err
	}
	lines, err := requestLines(posted)
	if err != nil {
		return "", nil, err
	}
	var out strings.Builder
	switch {
	case slices.Contains(lines, "command=ls-refs"):
		if r.Head != "" {
			packet(&out, r.Head+" HEAD symref-target:"+r.Symref+"\n")
		}
		for _, ref := range r.Refs {
			line := ref.Object + " " + ref.Name
			if ref.Peeled != "" {
				line += " peeled:" + ref.Peeled
			}
			packet(&out, line+"\n")
		}
		out.WriteString("0000")
	case slices.Contains(lines, "command=fetch"):
		var packed []Object
		for _, line := range lines {
			id, wanted := strings.CutPrefix(line, "want ")
			if !wanted {
				continue
			}
			chain, found := r.objectWithTagTargets(id)
			if !found {
				packet(&out, "ERR upload-pack: not our ref "+id+"\n")
				return ResultContentType, []byte(out.String()), nil
			}
			packed = append(packed, chain...)
		}
		pack, err := packfile(packed)
		if err != nil {
			return "", nil, err
		}
		packet(&out, "packfile\n")
		for chunk := range slices.Chunk(pack, 65515) {
			packet(&out, "\x01"+string(chunk))
		}
		out.WriteString("0000")
	default:
		return "", nil, fmt.Errorf("unsupported Git request %q", lines)
	}
	return ResultContentType, []byte(out.String()), nil
}

func (r Repository) objectWithTagTargets(id string) ([]Object, bool) {
	var chain []Object
	for {
		index := slices.IndexFunc(r.Objects, func(object Object) bool { return object.ID == id })
		if index < 0 {
			return chain, len(chain) != 0
		}
		object := r.Objects[index]
		chain = append(chain, object)
		target, isTag := strings.CutPrefix(string(object.Raw), "object ")
		if object.Kind != "tag" || !isTag {
			return chain, true
		}
		id, _, _ = strings.Cut(target, "\n")
	}
}

func requestLines(body []byte) ([]string, error) {
	var lines []string
	for len(body) != 0 {
		if len(body) < 4 {
			return nil, errors.New("truncated Git request packet")
		}
		length, err := strconv.ParseUint(string(body[:4]), 16, 16)
		if err != nil {
			return nil, err
		}
		if length < 4 {
			body = body[4:]
			continue
		}
		if int(length) > len(body) {
			return nil, errors.New("truncated Git request packet")
		}
		lines = append(lines, strings.TrimSuffix(string(body[4:length]), "\n"))
		body = body[length:]
	}
	return lines, nil
}

func packfile(objects []Object) ([]byte, error) {
	pack := []byte("PACK")
	pack = binary.BigEndian.AppendUint32(pack, 2)
	pack = binary.BigEndian.AppendUint32(pack, uint32(len(objects)))
	kinds := map[string]byte{"commit": 1, "tree": 2, "blob": 3, "tag": 4}
	for _, object := range objects {
		size := len(object.Raw)
		header := kinds[object.Kind]<<4 | byte(size&15)
		for size >>= 4; size != 0; size >>= 7 {
			pack = append(pack, header|0x80)
			header = byte(size & 0x7f)
		}
		pack = append(pack, header)
		var compressed bytes.Buffer
		writer := zlib.NewWriter(&compressed)
		if _, err := writer.Write(object.Raw); err != nil {
			return nil, err
		}
		if err := writer.Close(); err != nil {
			return nil, err
		}
		pack = append(pack, compressed.Bytes()...)
	}
	sum := sha1.Sum(pack)
	return append(pack, sum[:]...), nil
}
