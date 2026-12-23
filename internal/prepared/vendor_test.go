// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package prepared

// vendor_test.go checks the vendored proto subset against proto/MANIFEST:
//   - the closed set of .proto files (nothing extra, nothing missing);
//   - a sha256 per verbatim upstream file and for the derived file;
//   - each "BEGIN verbatim <Name> (upstream lines a-b)" block in the derived file is
//     byte-identical to the upstream block (its sha256 is recorded in MANIFEST, taken
//     from the hash-verified tarball when the subset was vendored);
//   - the derived file imports only the three vendored upstream files and declares no service.
// The upstream interactive_submission_service.proto itself is deliberately not vendored (#68).

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

const (
	manifestPath  = "proto/MANIFEST"
	tarballSHA256 = "de0d5968dba1fec983979a63bd9fab2d970a46d44f813ddfecf91745e0dadc8e"
	derivedPath   = "com/daml/ledger/api/v2/interactive/prepared_transaction_subset.proto"
)

type manifest struct {
	source, sourceSHA string
	files             map[string]string // vendored path -> sha256 (verbatim and derived)
	upstream          map[string]string // upstream-repo, upstream-tag, upstream-commit
	blocks            map[string]string // block name -> sha256
	order             []string          // block names in manifest order
}

func readManifest(t *testing.T) manifest {
	t.Helper()
	f, err := os.Open(manifestPath)
	if err != nil {
		t.Fatalf("open manifest: %v", err)
	}
	defer func() { _ = f.Close() }()
	m := manifest{files: map[string]string{}, blocks: map[string]string{}, upstream: map[string]string{}}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := sc.Text()
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		w := strings.Fields(line)
		switch w[0] {
		case "source":
			m.source = w[1]
		case "source-sha256":
			m.sourceSHA = w[1]
		case "upstream-repo", "upstream-tag", "upstream-commit":
			m.upstream[w[0]] = w[1]
		case "file", "derived":
			m.files[w[1]] = w[2]
		case "block":
			m.blocks[w[1]] = w[3]
			m.order = append(m.order, w[1])
		default:
			t.Fatalf("unknown manifest line %q", line)
		}
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	return m
}

func sum(b []byte) string { s := sha256.Sum256(b); return hex.EncodeToString(s[:]) }

func TestVendoredProtoManifest(t *testing.T) {
	m := readManifest(t)
	if m.sourceSHA != tarballSHA256 || !strings.HasSuffix(m.source, "/v3.7.4/canton-open-source-3.7.4-api.tar.gz") {
		t.Fatalf("manifest source is not the pinned 3.7.4 API tarball: %q %q", m.source, m.sourceSHA)
	}
	if m.upstream["upstream-repo"] != "https://github.com/digital-asset/canton" || m.upstream["upstream-tag"] != "v3.7.4" || m.upstream["upstream-commit"] != "53625856fac791672754f4bbe308f799172d695c" {
		t.Fatalf("manifest upstream repo/tag/commit wrong: %v", m.upstream)
	}
	if len(m.files) != 4 {
		t.Fatalf("manifest lists %d files, want 4 (3 verbatim + 1 derived)", len(m.files))
	}
	var onDisk []string
	err := filepath.WalkDir("proto", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() && strings.HasSuffix(p, ".proto") {
			onDisk = append(onDisk, filepath.ToSlash(strings.TrimPrefix(p, "proto"+string(filepath.Separator))))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	var listed []string
	for p := range m.files {
		listed = append(listed, p)
	}
	sort.Strings(onDisk)
	sort.Strings(listed)
	if strings.Join(onDisk, ",") != strings.Join(listed, ",") {
		t.Fatalf("proto files on disk %v differ from the manifest %v", onDisk, listed)
	}
	for p, want := range m.files {
		b, err := os.ReadFile(filepath.Join("proto", filepath.FromSlash(p)))
		if err != nil {
			t.Fatal(err)
		}
		if got := sum(b); got != want {
			t.Errorf("%s: sha256 %s, manifest says %s", p, got, want)
		}
	}
}

var beginRE = regexp.MustCompile(`^// BEGIN verbatim ([A-Za-z]+) \(upstream lines (\d+)-(\d+)\)$`)

// extractBlocks returns the text between each BEGIN/END verbatim marker pair, in order.
func extractBlocks(t *testing.T, src string) (names []string, blocks map[string]string) {
	t.Helper()
	blocks = map[string]string{}
	lines := strings.SplitAfter(src, "\n")
	for i := 0; i < len(lines); i++ {
		mm := beginRE.FindStringSubmatch(strings.TrimSuffix(lines[i], "\n"))
		if mm == nil {
			continue
		}
		end := "// END verbatim " + mm[1] + "\n"
		var b strings.Builder
		j := i + 1
		for ; j < len(lines) && lines[j] != end; j++ {
			b.WriteString(lines[j])
		}
		if j == len(lines) {
			t.Fatalf("block %s has no END marker", mm[1])
		}
		if _, dup := blocks[mm[1]]; dup {
			t.Fatalf("duplicate block %s", mm[1])
		}
		names = append(names, mm[1])
		blocks[mm[1]] = b.String()
		i = j
	}
	return names, blocks
}

func TestDerivedProtoBlocksByteIdentical(t *testing.T) {
	m := readManifest(t)
	b, err := os.ReadFile(filepath.Join("proto", filepath.FromSlash(derivedPath)))
	if err != nil {
		t.Fatal(err)
	}
	src := string(b)
	names, blocks := extractBlocks(t, src)
	if strings.Join(names, ",") != strings.Join(m.order, ",") {
		t.Fatalf("derived blocks %v, manifest blocks %v", names, m.order)
	}
	for _, n := range names {
		if got := sum([]byte(blocks[n])); got != m.blocks[n] {
			t.Errorf("block %s: sha256 %s, upstream block sha256 %s", n, got, m.blocks[n])
		}
	}
	if !strings.Contains(src, "// modified: extracted subset.") || !strings.Contains(src, "SPDX-License-Identifier: Apache-2.0") {
		t.Error("derived file lacks the Apache-2.0 SPDX header or the modified-subset notice")
	}
	var imports []string
	for _, l := range strings.Split(src, "\n") {
		if strings.HasPrefix(l, "import ") {
			imports = append(imports, l)
		}
		if strings.HasPrefix(strings.TrimSpace(l), "service ") {
			t.Errorf("derived file declares a service: %q", l)
		}
	}
	want := []string{
		"import \"com/daml/ledger/api/v2/interactive/interactive_submission_common_data.proto\";",
		"import \"com/daml/ledger/api/v2/interactive/transaction/v1/interactive_submission_data.proto\";",
		"import \"com/daml/ledger/api/v2/value.proto\";",
	}
	if strings.Join(imports, "\n") != strings.Join(want, "\n") {
		t.Errorf("derived imports %q, want exactly %q", imports, want)
	}
}

// TestDerivedBlockCheckFailingTwin: a one-byte edit inside a block must change its hash.
func TestDerivedBlockCheckFailingTwin(t *testing.T) {
	m := readManifest(t)
	b, err := os.ReadFile(filepath.Join("proto", filepath.FromSlash(derivedPath)))
	if err != nil {
		t.Fatal(err)
	}
	mut := strings.Replace(string(b), "HASHING_SCHEME_VERSION_V4 = 4;", "HASHING_SCHEME_VERSION_V4 = 5;", 1)
	if mut == string(b) {
		t.Fatal("twin: planted edit did not apply")
	}
	_, blocks := extractBlocks(t, mut)
	if sum([]byte(blocks["HashingSchemeVersion"])) == m.blocks["HashingSchemeVersion"] {
		t.Fatal("twin: an edited block still matched its upstream hash")
	}
}
