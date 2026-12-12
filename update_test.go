package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestNewerVersion(t *testing.T) {
	cases := []struct {
		latest, current string
		want            bool
	}{
		{"0.2.0", "0.1.0", true},
		{"v0.1.1", "0.1.0", true},
		{"0.10.0", "0.9.9", true},
		{"0.1", "0.1.0", false},
		{"0.1.0", "0.1.0", false},
		{"0.1.0", "0.2.0", false},
		{"1.0.0", "dev", false},
		{"garbage", "0.1.0", false},
	}
	for _, c := range cases {
		if got := newerVersion(c.latest, c.current); got != c.want {
			t.Errorf("newerVersion(%q, %q) = %v", c.latest, c.current, got)
		}
	}
}

func TestFetchAndDownloadUpdate(t *testing.T) {
	payload := []byte("fake zip payload")
	sum := sha256.Sum256(payload)
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/latest.json":
			fmt.Fprintf(w, `{"version":"0.2.0","url":"%s/a.zip","sha256":"%s","size":%d}`,
				srv.URL, hex.EncodeToString(sum[:]), len(payload))
		case "/a.zip":
			w.Write(payload)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	info, err := fetchUpdateInfo(context.Background(), srv.URL+"/latest.json")
	if err != nil {
		t.Fatal(err)
	}
	if info.Version != "0.2.0" {
		t.Fatalf("%+v", info)
	}
	dst := filepath.Join(t.TempDir(), "a.zip")
	if err := downloadUpdate(context.Background(), info, dst); err != nil {
		t.Fatal(err)
	}
	info.SHA256 = hex.EncodeToString(make([]byte, 32))
	if err := downloadUpdate(context.Background(), info, dst); err == nil {
		t.Fatal("坏的 SHA-256 应该报错")
	}
	if _, err := os.Stat(dst); !os.IsNotExist(err) {
		t.Fatal("校验失败要删掉下载的文件")
	}
	// 镜像：坏镜像跳过、退回 url；镜像对时不碰 url；不是 https 的镜像在读版本信息时就丢掉
	info.SHA256 = hex.EncodeToString(sum[:])
	info.Mirrors = []string{srv.URL + "/missing.zip", srv.URL + "/a.zip"}
	info.URL = srv.URL + "/missing.zip"
	if err := downloadUpdate(context.Background(), info, dst); err != nil {
		t.Fatalf("第二个镜像是好的，应该成功：%v", err)
	}
	info.Mirrors = []string{srv.URL + "/missing.zip"}
	info.URL = srv.URL + "/a.zip"
	if err := downloadUpdate(context.Background(), info, dst); err != nil {
		t.Fatalf("镜像坏了应该退回 url：%v", err)
	}
	if _, err := fetchUpdateInfo(context.Background(), "http://example.com/latest.json"); err == nil {
		t.Fatal("非 https 应该拒绝")
	}
}
