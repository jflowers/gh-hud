package dispatch

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
)

const v2PinnedTarballChecksum = "528ca8f31e1260ac12e3a1898227637fec5254fd0286f0b56dbe740b8ba87217"

// maxV2BinarySize is the decompression-bomb limit for the extracted v2 binary.
// The pinned tarball is ~124MiB and the extracted binary ~259MiB; 350MiB sits
// comfortably above both while still bounding a bomb.
const maxV2BinarySize = 350 * 1024 * 1024

func verifyV2Tarball(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("v2 tarball %s: %w", filepath.Base(path), err)
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return fmt.Errorf("hash v2 tarball %s: %w", filepath.Base(path), err)
	}
	got := hex.EncodeToString(h.Sum(nil))
	if got != v2PinnedTarballChecksum {
		return fmt.Errorf("v2 tarball checksum mismatch: expected %s got %s (file %s)", v2PinnedTarballChecksum, got, filepath.Base(path))
	}
	return nil
}

func fetchV2PinnedBinary(ctx context.Context, sourceURL, destDir string) (string, error) {
	if _, err := validateV2TarballURL(sourceURL); err != nil {
		return "", err
	}
	destDir, err := prepareV2DestDir(destDir)
	if err != nil {
		return "", err
	}
	tmpName, err := downloadV2Tarball(ctx, sourceURL)
	if err != nil {
		return "", err
	}
	defer func() { _ = os.Remove(tmpName) }()
	return extractVerifiedV2Tarball(tmpName, destDir)
}

// extractVerifiedV2Tarball is the supply chain's verify-extract-verify
// pipeline over a downloaded tarball: the tarball must hash to the pin,
// the extracted binary must hash to the pin, and both refusals fire
// before anything the pipeline produced is handed back.
func extractVerifiedV2Tarball(tarballPath, destDir string) (string, error) {
	if err := verifyV2Tarball(tarballPath); err != nil {
		return "", err
	}
	binPath, err := extractV2Tarball(tarballPath, destDir)
	if err != nil {
		return "", err
	}
	if err := verifyV2Binary(binPath); err != nil {
		return "", err
	}
	return binPath, nil
}

// validateV2TarballURL rejects a tarball source that is not an https URL
// with a host, before any request is built from it.
func validateV2TarballURL(sourceURL string) (*url.URL, error) {
	u, err := url.Parse(sourceURL)
	if err != nil {
		return nil, fmt.Errorf("v2 tarball source is not a valid URL: %w", err)
	}
	if u.Scheme != "https" {
		return nil, fmt.Errorf("v2 tarball source must use https: got %q", u.Scheme)
	}
	if u.Host == "" {
		return nil, fmt.Errorf("v2 tarball source missing host")
	}
	return u, nil
}

// prepareV2DestDir resolves where the extracted binary lands: an empty
// destDir gets a fresh temp dir, a named one is created when missing.
func prepareV2DestDir(destDir string) (string, error) {
	if destDir == "" {
		destDir, err := os.MkdirTemp("", "opencode-v2-*")
		if err != nil {
			return "", fmt.Errorf("create temp dir for v2 binary: %w", err)
		}
		return destDir, nil
	}
	if err := os.MkdirAll(destDir, 0o750); err != nil {
		return "", fmt.Errorf("create dest dir %s: %w", filepath.Base(destDir), err)
	}
	return destDir, nil
}

// downloadV2Tarball fetches sourceURL to a temp file and returns its
// path; the caller removes the file when done. Error paths clean up
// their own temp file.
func downloadV2Tarball(ctx context.Context, sourceURL string) (string, error) {
	tmpFile, err := os.CreateTemp("", "opencode-v2-*.tar.gz")
	if err != nil {
		return "", fmt.Errorf("create temp file for v2 tarball: %w", err)
	}
	tmpName := tmpFile.Name()
	ok := false
	defer func() {
		if !ok {
			tmpFile.Close()
			_ = os.Remove(tmpName)
		}
	}()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, sourceURL, nil)
	if err != nil {
		return "", fmt.Errorf("build request for v2 tarball: %w", err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("fetch v2 tarball %s: %w", filepath.Base(tmpName), err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("fetch v2 tarball %s: bad status %s", filepath.Base(tmpName), resp.Status)
	}
	// Bound the copy against a bomb-sized body: the pinned tarball is
	// ~124MiB, so anything past maxV2BinarySize cannot be the pin. The
	// deferred cleanup below removes the partial temp file (ok is
	// still false on this return).
	n, err := io.Copy(tmpFile, io.LimitReader(resp.Body, maxV2BinarySize+1))
	if err != nil {
		return "", fmt.Errorf("fetch v2 tarball %s: %w", filepath.Base(tmpName), err)
	}
	if n > maxV2BinarySize {
		return "", fmt.Errorf("fetch v2 tarball %s: too large (exceeds %d bytes)", filepath.Base(tmpName), maxV2BinarySize)
	}
	if err := tmpFile.Close(); err != nil {
		return "", fmt.Errorf("close v2 tarball %s: %w", filepath.Base(tmpName), err)
	}
	ok = true
	return tmpName, nil
}

func extractV2Tarball(tarballPath, destDir string) (string, error) {
	f, err := os.Open(tarballPath)
	if err != nil {
		return "", fmt.Errorf("open v2 tarball %s: %w", filepath.Base(tarballPath), err)
	}
	defer f.Close()
	gr, err := gzip.NewReader(f)
	if err != nil {
		return "", fmt.Errorf("open v2 tarball %s: %w", filepath.Base(tarballPath), err)
	}
	defer gr.Close()
	tr := tar.NewReader(gr)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return "", fmt.Errorf("extract v2 tarball %s: %w", filepath.Base(tarballPath), err)
		}
		name := v2TarballEntryName(hdr)
		if name == "" {
			continue
		}
		return extractV2TarballEntry(tr, name, hdr.Size, destDir)
	}
	return "", fmt.Errorf("v2 tarball %s contains no executable", filepath.Base(tarballPath))
}

// v2TarballEntryName reports the file name an archive member extracts
// as, or "" when the member is not the binary the tarball ships: only
// regular files count, and a name that is not "opencode" but carries an
// extension (README.md, checksums.txt, …) is documentation, not code.
func v2TarballEntryName(hdr *tar.Header) string {
	if hdr.Typeflag != tar.TypeReg {
		return ""
	}
	name := filepath.Base(hdr.Name)
	if name == "" || name == "." {
		return ""
	}
	if name != "opencode" && filepath.Ext(name) != "" {
		return ""
	}
	return name
}

// extractV2TarballEntry writes one archive member to destDir under
// name, bounding the decompressed size (maxV2BinarySize) against a
// bomb, and makes it executable. It returns the extracted path.
// A member whose declared size exceeds the bound is refused before
// any bytes are written, so that path creates no file to clean up;
// the copy stays bounded by io.LimitReader and a post-copy size
// check as defense-in-depth against a header that lies about its
// size. Every failure after the file is created removes it: a
// truncated or oversized binary left behind would be picked up as
// if it were the pinned artifact, so extraction is all-or-nothing.
func extractV2TarballEntry(tr *tar.Reader, name string, size int64, destDir string) (string, error) {
	if size > maxV2BinarySize {
		return "", fmt.Errorf("extract v2 binary %s: too large (exceeds %d bytes)", name, maxV2BinarySize)
	}
	destPath := filepath.Join(destDir, name)
	out, err := os.OpenFile(destPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return "", fmt.Errorf("extract v2 binary %s: %w", name, err)
	}
	n, err := io.Copy(out, io.LimitReader(tr, maxV2BinarySize+1))
	if err != nil {
		_ = out.Close()
		_ = os.Remove(destPath)
		return "", fmt.Errorf("extract v2 binary %s: %w", name, err)
	}
	if n > maxV2BinarySize {
		_ = out.Close()
		_ = os.Remove(destPath)
		return "", fmt.Errorf("extract v2 binary %s: too large (exceeds %d bytes)", name, maxV2BinarySize)
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(destPath)
		return "", fmt.Errorf("close v2 binary %s: %w", name, err)
	}
	if err := os.Chmod(destPath, 0o700); err != nil { // #nosec G302 -- the pinned binary must be executable; owner-only access
		_ = os.Remove(destPath)
		return "", fmt.Errorf("chmod v2 binary %s: %w", name, err)
	}
	return destPath, nil
}

// verifyV2Binary refuses any binary that is not exactly the pinned v2
// opencode: present, a file, executable, and content-addressed by SHA256
// (FR-010 — nothing executes before its checksum is verified). A binary
// that fails here never runs, and the caller treats that as unconfined.
// The checksum mismatch is a v2RedactedError — checksums and versions
// name no host paths — so the dispatch refusal carries it verbatim
// (FR-007); every other failure here carries the binary's path and is
// collapsed by the caller.
func verifyV2Binary(bin string) error {
	st, err := os.Stat(bin) // #nosec G703 -- path comes from the pinned-binary discovery chain (GH_HUD_OPENCODE_V2_BINARY / staging dir / PATH lookup); the SHA256 verification below refuses anything that is not the pinned binary
	if err != nil {
		return fmt.Errorf("v2 probe binary: %w", err)
	}
	if st.IsDir() {
		return fmt.Errorf("v2 probe binary %s is a directory", bin)
	}
	if st.Mode()&0o111 == 0 {
		return fmt.Errorf("v2 probe binary %s is not executable", bin)
	}
	f, err := os.Open(bin) // #nosec G703 -- path comes from the pinned-binary discovery chain (GH_HUD_OPENCODE_V2_BINARY / staging dir / PATH lookup); the SHA256 verification below refuses anything that is not the pinned binary
	if err != nil {
		return fmt.Errorf("v2 probe binary: %w", err)
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return fmt.Errorf("hash v2 probe binary: %w", err)
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != v2PinnedChecksum {
		return &v2RedactedError{reason: fmt.Sprintf("v2 probe binary checksum %s does not match the pinned opencode v%s checksum %s", got, v2PinnedVersion, v2PinnedChecksum)}
	}
	return nil
}
