package selfupdate

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

const repo = "alyoxx/tnl"

type ghRelease struct {
	TagName string `json:"tag_name"`
}

func Update(ctx context.Context, currentVersion string) (string, bool, error) {
	if runtime.GOOS != "linux" {
		return "", false, fmt.Errorf("self-update supports linux; current OS: %s", runtime.GOOS)
	}
	arch := runtime.GOARCH
	if arch != "amd64" && arch != "arm64" {
		return "", false, fmt.Errorf("unsupported architecture: %s", arch)
	}
	assetName := "tnl-linux-" + arch

	client := &http.Client{Timeout: 30 * time.Second}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.github.com/repos/"+repo+"/releases/latest", nil)
	if err != nil {
		return "", false, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "tnl-updater")

	resp, err := client.Do(req)
	if err != nil {
		return "", false, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", false, fmt.Errorf("github API HTTP %d", resp.StatusCode)
	}

	var rel ghRelease
	if err := json.NewDecoder(resp.Body).Decode(&rel); err != nil {
		return "", false, err
	}
	if rel.TagName == "" {
		return "", false, errors.New("empty release tag")
	}
	if strings.TrimPrefix(rel.TagName, "v") == strings.TrimPrefix(currentVersion, "v") {
		return rel.TagName, false, nil
	}

	baseDL := fmt.Sprintf("https://github.com/%s/releases/download/%s", repo, rel.TagName)
	sums, err := fetchChecksumMap(ctx, client, baseDL+"/SHA256SUMS")
	if err != nil {
		return "", false, err
	}
	expectedHash, ok := sums[assetName]
	if !ok {
		return "", false, fmt.Errorf("checksum for %s not found in SHA256SUMS", assetName)
	}

	exePath, err := os.Executable()
	if err != nil {
		return "", false, err
	}
	exePath, err = filepath.EvalSymlinks(exePath)
	if err != nil {
		return "", false, err
	}

	dlReq, err := http.NewRequestWithContext(ctx, http.MethodGet, baseDL+"/"+assetName, nil)
	if err != nil {
		return "", false, err
	}
	dlClient := &http.Client{Timeout: 5 * time.Minute}
	dlResp, err := dlClient.Do(dlReq)
	if err != nil {
		return "", false, err
	}
	defer dlResp.Body.Close()
	if dlResp.StatusCode != http.StatusOK {
		return "", false, fmt.Errorf("download binary HTTP %d", dlResp.StatusCode)
	}

	tmp, err := os.CreateTemp(filepath.Dir(exePath), "tnl-update-*.tmp")
	if err != nil {
		return "", false, fmt.Errorf("cannot write to %s (try with sudo): %w", filepath.Dir(exePath), err)
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	hasher := sha256.New()
	if _, err := io.Copy(io.MultiWriter(tmp, hasher), io.LimitReader(dlResp.Body, 128<<20)); err != nil {
		_ = tmp.Close()
		return "", false, err
	}
	if err := tmp.Chmod(0o755); err != nil {
		_ = tmp.Close()
		return "", false, err
	}
	if err := tmp.Close(); err != nil {
		return "", false, err
	}

	actualHash := hex.EncodeToString(hasher.Sum(nil))
	if !strings.EqualFold(actualHash, expectedHash) {
		return "", false, fmt.Errorf("checksum mismatch: expected %s, got %s", expectedHash, actualHash)
	}

	if err := os.Rename(tmpPath, exePath); err != nil {
		return "", false, fmt.Errorf("failed to replace binary (try with sudo): %w", err)
	}
	cleanup = false
	return rel.TagName, true, nil
}

func fetchChecksumMap(ctx context.Context, client *http.Client, url string) (map[string]string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("fetch SHA256SUMS HTTP %d", resp.StatusCode)
	}
	out := make(map[string]string)
	sc := bufio.NewScanner(io.LimitReader(resp.Body, 1<<20))
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) >= 2 {
			name := strings.TrimPrefix(fields[1], "*")
			out[filepath.Base(name)] = strings.ToLower(fields[0])
		}
	}
	return out, sc.Err()
}
