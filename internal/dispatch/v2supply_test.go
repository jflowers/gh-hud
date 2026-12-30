package dispatch

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// testTarEntry is one member of a test tarball.
type testTarEntry struct {
	name    string
	content string
	isDir   bool
}

// endlessZeroes is an io.Reader that yields zero bytes forever. The
// oversized-entry fixture streams it through gzip so the tarball on
// disk stays tiny while the entry's declared size stays real.
type endlessZeroes struct{}

func (endlessZeroes) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = 0
	}
	return len(p), nil
}

// writeTestTarball writes a gzip tarball holding entries and returns its
// path. It is the fixture builder for the v2 supply tests: no network,
// no pinned binary, just the archive shapes extractV2Tarball must read.
func writeTestTarball(t *testing.T, entries []testTarEntry) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "v2-test.tar.gz")
	f, err := os.Create(path)
	if err != nil {
		t.Fatalf("create tarball: %v", err)
	}
	defer f.Close()
	gw := gzip.NewWriter(f)
	tw := tar.NewWriter(gw)
	for _, e := range entries {
		hdr := &tar.Header{Name: e.name, Mode: 0o755}
		if e.isDir {
			hdr.Typeflag = tar.TypeDir
			if err := tw.WriteHeader(hdr); err != nil {
				t.Fatalf("write dir header %s: %v", e.name, err)
			}
			continue
		}
		hdr.Typeflag = tar.TypeReg
		hdr.Size = int64(len(e.content))
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatalf("write header %s: %v", e.name, err)
		}
		if _, err := tw.Write([]byte(e.content)); err != nil {
			t.Fatalf("write %s: %v", e.name, err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatalf("close tar: %v", err)
	}
	if err := gw.Close(); err != nil {
		t.Fatalf("close gzip: %v", err)
	}
	return path
}

// serveV2Tarball stands up an https-shaped source serving body at every
// path, and returns its URL and a shutdown func.
func serveV2Tarball(t *testing.T, status int, body []byte) (string, func()) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(status)
		_, _ = w.Write(body)
	}))
	return srv.URL, srv.Close
}

// TestValidateV2TarballURL is the source-validation contract: only an
// https URL with a host passes, and every refusal names what was wrong.
func TestValidateV2TarballURL(t *testing.T) {
	t.Run("accepts an https URL with a host", func(t *testing.T) {
		u, err := validateV2TarballURL("https://example.com/opencode.tgz")
		if err != nil {
			t.Fatalf("validateV2TarballURL: %v", err)
		}
		if u.Host != "example.com" {
			t.Errorf("host = %q, want example.com", u.Host)
		}
	})
	for name, tc := range map[string]struct {
		url  string
		want string
	}{
		"unparseable":  {"https://[::1", "not a valid URL"},
		"plain http":   {"http://example.com/opencode.tgz", "must use https"},
		"ftp scheme":   {"ftp://example.com/opencode.tgz", "must use https"},
		"empty scheme": {"//example.com/opencode.tgz", "must use https"},
		"no host":      {"https:///opencode.tgz", "missing host"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := validateV2TarballURL(tc.url)
			if err == nil {
				t.Fatalf("validateV2TarballURL(%q) = nil error; want a refusal", tc.url)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("refusal = %q; want it to name %q", err, tc.want)
			}
		})
	}
}

// TestPrepareV2DestDir is the destination contract: an empty destDir
// gets a fresh temp dir, a named one is created when missing.
func TestPrepareV2DestDir(t *testing.T) {
	t.Run("empty destDir gets a temp dir", func(t *testing.T) {
		dir, err := prepareV2DestDir("")
		if err != nil {
			t.Fatalf("prepareV2DestDir(\"\"): %v", err)
		}
		defer os.RemoveAll(dir)
		st, err := os.Stat(dir)
		if err != nil || !st.IsDir() {
			t.Errorf("prepared dir %s missing or not a directory (stat: %v)", dir, err)
		}
	})
	t.Run("named destDir is created", func(t *testing.T) {
		want := filepath.Join(t.TempDir(), "nested", "bin")
		got, err := prepareV2DestDir(want)
		if err != nil {
			t.Fatalf("prepareV2DestDir(%q): %v", want, err)
		}
		if got != want {
			t.Errorf("prepared dir = %q, want %q", got, want)
		}
		if st, err := os.Stat(want); err != nil || !st.IsDir() {
			t.Errorf("dest dir %s missing or not a directory (stat: %v)", want, err)
		}
	})
}

// TestDownloadV2Tarball is the download contract: a 200 body lands in
// the temp file byte-for-byte, and every failure refuses with the fetch
// context. The temp file is the caller's to remove.
func TestDownloadV2Tarball(t *testing.T) {
	t.Run("200 body is downloaded verbatim", func(t *testing.T) {
		body := []byte("tarball-bytes")
		url, shutdown := serveV2Tarball(t, http.StatusOK, body)
		defer shutdown()
		path, err := downloadV2Tarball(context.Background(), url)
		if err != nil {
			t.Fatalf("downloadV2Tarball: %v", err)
		}
		defer os.Remove(path)
		got, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read downloaded tarball: %v", err)
		}
		if !bytes.Equal(got, body) {
			t.Errorf("downloaded %q, want %q", got, body)
		}
	})
	t.Run("non-200 status refuses", func(t *testing.T) {
		url, shutdown := serveV2Tarball(t, http.StatusInternalServerError, []byte("boom"))
		defer shutdown()
		_, err := downloadV2Tarball(context.Background(), url)
		if err == nil {
			t.Fatal("downloadV2Tarball succeeded on a 500; want a refusal")
		}
		if !strings.Contains(err.Error(), "bad status") {
			t.Errorf("refusal = %q; want it to name the bad status", err)
		}
	})
	t.Run("unreachable server refuses", func(t *testing.T) {
		url, shutdown := serveV2Tarball(t, http.StatusOK, nil)
		shutdown() // close before the request so the connection fails
		_, err := downloadV2Tarball(context.Background(), url)
		if err == nil {
			t.Fatal("downloadV2Tarball succeeded against a closed server; want a refusal")
		}
		if !strings.Contains(err.Error(), "fetch v2 tarball") {
			t.Errorf("refusal = %q; want it to name the fetch", err)
		}
	})
}

// TestFetchV2PinnedBinary_Refuses is the pinned-fetch contract: the
// pipeline refuses before extraction on a bad source, a bad status, or
// a tarball that does not hash to the pin. The happy path needs the
// real pinned tarball, which extractV2Tarball's own tests cover.
func TestFetchV2PinnedBinary_Refuses(t *testing.T) {
	t.Run("http source refuses before any request", func(t *testing.T) {
		_, err := fetchV2PinnedBinary(context.Background(), "http://example.com/opencode.tgz", t.TempDir())
		if err == nil {
			t.Fatal("fetchV2PinnedBinary accepted an http source; want a refusal")
		}
		if !strings.Contains(err.Error(), "must use https") {
			t.Errorf("refusal = %q; want it to name the scheme", err)
		}
	})
	t.Run("unreachable https source refuses", func(t *testing.T) {
		// Port 1 on loopback answers nothing, so the fetch itself fails.
		// The status and checksum branches downstream are the
		// downloadV2Tarball and verifyV2Tarball tests' contracts; the
		// pinned checksum makes the happy path itself untestable without
		// the real tarball.
		_, err := fetchV2PinnedBinary(context.Background(), "https://127.0.0.1:1/opencode.tgz", t.TempDir())
		if err == nil {
			t.Fatal("fetchV2PinnedBinary succeeded against an unreachable source; want a refusal")
		}
		if !strings.Contains(err.Error(), "fetch v2 tarball") {
			t.Errorf("refusal = %q; want it to name the fetch", err)
		}
	})
}

// TestV2TarballEntryName is the member-filter contract: only regular
// files extract, a name with an extension that is not "opencode" is
// documentation, and "opencode" itself always extracts.
func TestV2TarballEntryName(t *testing.T) {
	for name, tc := range map[string]struct {
		hdr  tar.Header
		want string
	}{
		"the binary":                {tar.Header{Name: "opencode", Typeflag: tar.TypeReg}, "opencode"},
		"nested binary":             {tar.Header{Name: "pkg/opencode", Typeflag: tar.TypeReg}, "opencode"},
		"extensionless file":        {tar.Header{Name: "LICENSE", Typeflag: tar.TypeReg}, "LICENSE"},
		"extension file is skipped": {tar.Header{Name: "README.md", Typeflag: tar.TypeReg}, ""},
		"directory is skipped":      {tar.Header{Name: "pkg", Typeflag: tar.TypeDir}, ""},
		"dot member is skipped":     {tar.Header{Name: ".", Typeflag: tar.TypeReg}, ""},
		"symlink member is skipped": {tar.Header{Name: "opencode", Typeflag: tar.TypeSymlink}, ""},
		"empty name is skipped":     {tar.Header{Name: "", Typeflag: tar.TypeReg}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			if got := v2TarballEntryName(&tc.hdr); got != tc.want {
				t.Errorf("v2TarballEntryName(%+v) = %q, want %q", tc.hdr, got, tc.want)
			}
		})
	}
}

// TestExtractV2Tarball is the extraction contract: the first
// extractable member lands under destDir executable with its content
// intact, documentation members are skipped, and a tarball without an
// extractable member — or one that is not a tarball at all — refuses.
func TestExtractV2Tarball(t *testing.T) {
	t.Run("extracts the binary executable and skips docs", func(t *testing.T) {
		tarball := writeTestTarball(t, []testTarEntry{
			{name: "pkg", isDir: true},
			{name: "README.md", content: "documentation"},
			{name: "opencode", content: "binary-bytes"},
		})
		destDir := t.TempDir()
		got, err := extractV2Tarball(tarball, destDir)
		if err != nil {
			t.Fatalf("extractV2Tarball: %v", err)
		}
		want := filepath.Join(destDir, "opencode")
		if got != want {
			t.Errorf("extracted path = %q, want %q", got, want)
		}
		data, err := os.ReadFile(want)
		if err != nil {
			t.Fatalf("read extracted binary: %v", err)
		}
		if string(data) != "binary-bytes" {
			t.Errorf("extracted content = %q, want %q", data, "binary-bytes")
		}
		st, err := os.Stat(want)
		if err != nil {
			t.Fatalf("stat extracted binary: %v", err)
		}
		if st.Mode().Perm() != 0o700 {
			t.Errorf("extracted mode = %o, want 700", st.Mode().Perm())
		}
		if _, err := os.Stat(filepath.Join(destDir, "README.md")); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("documentation member was extracted too (stat: %v)", err)
		}
	})
	t.Run("tarball without an extractable member refuses", func(t *testing.T) {
		tarball := writeTestTarball(t, []testTarEntry{
			{name: "README.md", content: "documentation"},
		})
		_, err := extractV2Tarball(tarball, t.TempDir())
		if err == nil {
			t.Fatal("extractV2Tarball succeeded without an executable; want a refusal")
		}
		if !strings.Contains(err.Error(), "contains no executable") {
			t.Errorf("refusal = %q; want it to name the missing executable", err)
		}
	})
	t.Run("garbage gzip refuses", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "garbage.tar.gz")
		if err := os.WriteFile(path, []byte("not gzip at all"), 0o600); err != nil {
			t.Fatalf("write garbage: %v", err)
		}
		_, err := extractV2Tarball(path, t.TempDir())
		if err == nil {
			t.Fatal("extractV2Tarball succeeded on garbage; want a refusal")
		}
		if !strings.Contains(err.Error(), "open v2 tarball") {
			t.Errorf("refusal = %q; want it to name the unreadable tarball", err)
		}
	})
	t.Run("gzip of non-tar content refuses", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "notatar.tar.gz")
		f, err := os.Create(path)
		if err != nil {
			t.Fatalf("create: %v", err)
		}
		gw := gzip.NewWriter(f)
		if _, err := gw.Write([]byte("plain bytes, not a tar")); err != nil {
			t.Fatalf("gzip write: %v", err)
		}
		if err := gw.Close(); err != nil {
			t.Fatalf("gzip close: %v", err)
		}
		f.Close()
		_, err = extractV2Tarball(path, t.TempDir())
		if err == nil {
			t.Fatal("extractV2Tarball succeeded on a non-tar payload; want a refusal")
		}
		if !strings.Contains(err.Error(), "extract v2 tarball") {
			t.Errorf("refusal = %q; want it to name the extraction", err)
		}
	})
	t.Run("missing tarball refuses", func(t *testing.T) {
		_, err := extractV2Tarball(filepath.Join(t.TempDir(), "absent.tar.gz"), t.TempDir())
		if err == nil {
			t.Fatal("extractV2Tarball succeeded on a missing file; want a refusal")
		}
		if !strings.Contains(err.Error(), "open v2 tarball") {
			t.Errorf("refusal = %q; want it to name the open", err)
		}
	})
	t.Run("unwritable dest dir refuses", func(t *testing.T) {
		tarball := writeTestTarball(t, []testTarEntry{
			{name: "opencode", content: "binary-bytes"},
		})
		_, err := extractV2Tarball(tarball, filepath.Join(t.TempDir(), "missing", "dir"))
		if err == nil {
			t.Fatal("extractV2Tarball succeeded into an unwritable dest dir; want a refusal")
		}
		if !strings.Contains(err.Error(), "extract v2 binary") {
			t.Errorf("refusal = %q; want it to name the extraction", err)
		}
	})
	t.Run("oversized entry refuses and leaves no residue", func(t *testing.T) {
		// The entry's declared size is one byte over the bound, streamed
		// as zeros so the gzip'd fixture stays tiny on disk. The refusal
		// must fire before any bytes are written: the declared size
		// alone refuses the entry, and nothing may land in destDir.
		path := filepath.Join(t.TempDir(), "oversize.tar.gz")
		f, err := os.Create(path)
		if err != nil {
			t.Fatalf("create: %v", err)
		}
		gw := gzip.NewWriter(f)
		tw := tar.NewWriter(gw)
		hdr := &tar.Header{Name: "opencode", Mode: 0o755, Typeflag: tar.TypeReg, Size: maxV2BinarySize + 1}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatalf("write header: %v", err)
		}
		if _, err := io.CopyN(tw, endlessZeroes{}, maxV2BinarySize+1); err != nil {
			t.Fatalf("stream oversized entry: %v", err)
		}
		if err := tw.Close(); err != nil {
			t.Fatalf("close tar: %v", err)
		}
		if err := gw.Close(); err != nil {
			t.Fatalf("close gzip: %v", err)
		}
		f.Close()
		destDir := t.TempDir()
		_, err = extractV2Tarball(path, destDir)
		if err == nil {
			t.Fatal("extractV2Tarball succeeded on an oversized entry; want a refusal")
		}
		if !strings.Contains(err.Error(), "too large") {
			t.Errorf("refusal = %q; want it to name the size bound", err)
		}
		if _, err := os.Stat(filepath.Join(destDir, "opencode")); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("refused extraction left a binary behind (stat: %v)", err)
		}
	})
	t.Run("truncated entry refuses and leaves no residue", func(t *testing.T) {
		// The header declares a small size the stream never delivers, so
		// the entry passes the declared-size pre-check and the copy fails
		// mid-extraction — the other path that must clean up.
		path := filepath.Join(t.TempDir(), "truncated.tar.gz")
		f, err := os.Create(path)
		if err != nil {
			t.Fatalf("create: %v", err)
		}
		gw := gzip.NewWriter(f)
		tw := tar.NewWriter(gw)
		hdr := &tar.Header{Name: "opencode", Mode: 0o755, Typeflag: tar.TypeReg, Size: 4096}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatalf("write header: %v", err)
		}
		// One flushed block of entry data, then the stream ends without
		// the declared size being satisfied. tar.Writer.Close would
		// reject that ("missed writing N bytes"), so it is deliberately
		// skipped: the archive simply stops mid-entry, which is the
		// truncation the copy path must survive.
		if _, err := tw.Write(bytes.Repeat([]byte("a"), 512)); err != nil {
			t.Fatalf("write short entry: %v", err)
		}
		if err := gw.Close(); err != nil {
			t.Fatalf("close gzip: %v", err)
		}
		f.Close()
		destDir := t.TempDir()
		_, err = extractV2Tarball(path, destDir)
		if err == nil {
			t.Fatal("extractV2Tarball succeeded on a truncated entry; want a refusal")
		}
		if !strings.Contains(err.Error(), "unexpected EOF") {
			t.Errorf("refusal = %q; want it to name the truncated stream", err)
		}
		if _, err := os.Stat(filepath.Join(destDir, "opencode")); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("failed extraction left a binary behind (stat: %v)", err)
		}
	})
}

// TestExtractVerifiedV2Tarball_Refuses is the verify-extract-verify
// pipeline's contract: a tarball that does not hash to the pin refuses
// before anything is extracted. The pass-through tail needs the real
// pinned tarball, which TestV2Pin guards by content.
func TestExtractVerifiedV2Tarball_Refuses(t *testing.T) {
	tarball := writeTestTarball(t, []testTarEntry{
		{name: "opencode", content: "not the pinned binary"},
	})
	destDir := t.TempDir()
	_, err := extractVerifiedV2Tarball(tarball, destDir)
	if err == nil {
		t.Fatal("extractVerifiedV2Tarball accepted a tarball that does not hash to the pin; want a refusal")
	}
	if !strings.Contains(err.Error(), "checksum mismatch") {
		t.Errorf("refusal = %q; want it to name the checksum mismatch", err)
	}
	if _, err := os.Stat(filepath.Join(destDir, "opencode")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a refused pipeline still extracted a binary (stat: %v)", err)
	}
}

// TestVerifyV2Tarball is the checksum contract: a file that does not
// hash to the pin refuses naming both digests; a missing file refuses
// naming the file.
func TestVerifyV2Tarball(t *testing.T) {
	t.Run("content that is not the pin refuses", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "wrong.tar.gz")
		if err := os.WriteFile(path, []byte("some other bytes"), 0o600); err != nil {
			t.Fatalf("write: %v", err)
		}
		err := verifyV2Tarball(path)
		if err == nil {
			t.Fatal("verifyV2Tarball accepted foreign content; want a refusal")
		}
		for _, want := range []string{"checksum mismatch", v2PinnedTarballChecksum} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("refusal = %q; want it to name %q", err, want)
			}
		}
	})
	t.Run("missing file refuses", func(t *testing.T) {
		err := verifyV2Tarball(filepath.Join(t.TempDir(), "absent.tar.gz"))
		if err == nil {
			t.Fatal("verifyV2Tarball accepted a missing file; want a refusal")
		}
	})
}
