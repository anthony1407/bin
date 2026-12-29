package main

import (
	"bytes"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"bin/internal/config"
)

func TestServerOverrides(t *testing.T) {
	cases := []struct {
		args []string
		want map[string]string
	}{
		{nil, map[string]string{}},
		{[]string{"/data"}, map[string]string{"BIN_DATA_DIR": "/data"}},
		{[]string{"/data", "--console-address", ":9001"}, map[string]string{"BIN_DATA_DIR": "/data", "BIN_CONSOLE_ADDR": ":9001"}},
		{[]string{"--address=:9100", "/srv/bin", "--console-address=:9101"},
			map[string]string{"BIN_DATA_DIR": "/srv/bin", "BIN_S3_ADDR": ":9100", "BIN_CONSOLE_ADDR": ":9101"}},
	}
	for _, tc := range cases {
		got, err := serverOverrides(tc.args)
		if err != nil || !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%q: got %v, %v; want %v", tc.args, got, err, tc.want)
		}
	}
	for _, bad := range [][]string{{"--port", "9000"}, {"/a", "/b"}, {"--address"}} {
		if _, err := serverOverrides(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestHealthURL(t *testing.T) {
	for _, tc := range []struct {
		recorded, setting string
		tls               bool
		want              string
	}{
		{"https://[::]:9101", ":9001", false, "https://127.0.0.1:9101/api/v1/health"},
		{"http://127.0.0.1:9101", "", true, "http://127.0.0.1:9101/api/v1/health"},
		{"", ":9201", false, "http://127.0.0.1:9201/api/v1/health"},
		{"", "", true, "https://127.0.0.1:9001/api/v1/health"},
	} {
		if got, err := healthURL(tc.recorded, tc.setting, tc.tls); err != nil || got != tc.want {
			t.Errorf("%+v: %s %v", tc, got, err)
		}
	}
	if _, err := healthURL("", "no-port", false); err == nil {
		t.Error("an address without port was accepted")
	}
}

func TestListenURLs(t *testing.T) {
	got := listenURLs("https", &net.TCPAddr{IP: net.IPv4(192, 0, 2, 1), Port: 9000})
	if len(got) != 1 || got[0] != "https://192.0.2.1:9000" {
		t.Errorf("one address: %v", got)
	}
	for _, u := range listenURLs("https", &net.TCPAddr{IP: net.IPv6unspecified, Port: 9000}) {
		if !strings.HasPrefix(u, "https://") {
			t.Errorf("all addresses: %s", u)
		}
	}
}

func TestStartupWarnings(t *testing.T) {
	// Its own environment: the one the tests run in may have BIN_ variables.
	for environ, want := range map[string]string{
		"BIN_REGION=eu-west-1": "", "BIN_ROOT_SECRET=x": "BIN_ROOT_SECRET is not a bin setting", "BIN_IMAGE=bin:ci": "BIN_IMAGE is not a bin setting",
	} {
		var logged bytes.Buffer
		startupWarnings(slog.New(slog.NewTextHandler(&logged, nil)), &config.Config{RootSecretKey: "a-long-one-of-my-own"}, []string{environ})
		if got := logged.String(); (want == "") != (got == "") || !strings.Contains(got, want) {
			t.Errorf("%s: %q, want %q", environ, got, want)
		}
	}
	for name, tc := range map[string]struct {
		cfg  config.Config
		want string // "": no warning
	}{
		"good":            {config.Config{RootSecretKey: "a-long-one-of-my-own"}, ""},
		"short":           {config.Config{RootSecretKey: "short-one"}, "only 9 characters"},
		"documented":      {config.Config{RootSecretKey: "change-me-to-something-long"}, "anyone can read"},
		"http share link": {config.Config{RootSecretKey: "a-long-one-of-my-own", TLSCert: "c", PublicURL: "http://s3.example.com"}, "BIN_PUBLIC_URL starts with http://"},
		"https links": {config.Config{RootSecretKey: "a-long-one-of-my-own", TLSCert: "c",
			PublicURL: "https://s3.example.com", ConsoleURL: "https://bin.example.com"}, ""},
		"http without TLS": {config.Config{RootSecretKey: "a-long-one-of-my-own", PublicURL: "http://s3.example.com"}, ""},
	} {
		var logged bytes.Buffer
		startupWarnings(slog.New(slog.NewTextHandler(&logged, nil)), &tc.cfg, nil)
		if got := logged.String(); (tc.want == "") != (got == "") || !strings.Contains(got, tc.want) {
			t.Errorf("%s: %q, want %q", name, got, tc.want)
		}
		if strings.Contains(logged.String(), tc.cfg.RootSecretKey) {
			t.Errorf("%s: the secret is in the log", name)
		}
	}
}

// Every secret the documentation shows is recognized as an example.
func TestDocumentedSecretsAreExamples(t *testing.T) {
	re := regexp.MustCompile(`(?:BIN_ROOT_SECRET_KEY|BIN_ROOT_PASSWORD|BIN_SECRET_KEY)[=:] ?(?:\$\{[A-Z_]+:-)?([a-z][a-z-]{7,})`)
	found := 0
	for _, name := range []string{"README.md", ".env.example", "docker-compose.yml", "docker-compose.dev.yml", "cmd/bin/main.go"} {
		data, err := os.ReadFile(filepath.Join("..", "..", name))
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range re.FindAllStringSubmatch(string(data), -1) {
			found++
			if !exampleSecrets[m[1]] {
				t.Errorf("%s shows %q, which exampleSecrets lacks", name, m[1])
			}
		}
	}
	if found < 4 {
		t.Errorf("only %d examples found: the pattern no longer matches", found)
	}
}
