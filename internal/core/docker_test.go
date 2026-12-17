package core

import (
	"encoding/json"
	"slices"
	"testing"
	"time"
)

// `docker inspect` parsing.

const inspectSample = `[
  {
    "Id": "3f1e5c9a2b7d4e6f8a0b1c2d3e4f5a6b7c8d9e0f1a2b3c4d5e6f7a8b9c0d1e2f",
    "Name": "/shop-db",
    "Image": "sha256:1111",
    "State": {"Status": "running", "StartedAt": "2026-12-17T01:02:03.123456789Z"},
    "Config": {
      "Image": "postgres:16",
      "Labels": {
        "com.docker.compose.project": "shop",
        "com.docker.compose.project.working_dir": "/Users/test/Desktop/develop/shop"
      }
    },
    "NetworkSettings": {
      "Ports": {
        "5432/tcp": [{"HostIp": "0.0.0.0", "HostPort": "5432"}, {"HostIp": "::", "HostPort": "5432"}],
        "6379/tcp": [{"HostIp": "127.0.0.1", "HostPort": "6399"}],
        "9000/udp": [{"HostIp": "0.0.0.0", "HostPort": "9000"}],
        "8080/tcp": null
      }
    }
  }
]`

func TestContainerFromInspect(t *testing.T) {
	var parsed []dockerInspect
	if err := json.Unmarshal([]byte(inspectSample), &parsed); err != nil {
		t.Fatal(err)
	}
	if len(parsed) != 1 {
		t.Fatalf("parsed %d entries", len(parsed))
	}
	got := containerFromInspect(parsed[0])

	if got.ID != "3f1e5c9a2b7d4e6f8a0b1c2d3e4f5a6b7c8d9e0f1a2b3c4d5e6f7a8b9c0d1e2f" || got.Name != "shop-db" {
		t.Errorf("id/name = %q / %q", got.ID, got.Name)
	}
	if got.Image != "postgres:16" || got.State != "running" {
		t.Errorf("image/state = %q / %q", got.Image, got.State)
	}
	if got.ComposeProject != "shop" || got.ComposeWorkDir != "/Users/test/Desktop/develop/shop" {
		t.Errorf("compose = %q / %q", got.ComposeProject, got.ComposeWorkDir)
	}
	want := time.Date(2026, 12, 17, 1, 2, 3, 123456789, time.UTC)
	if !got.StartedAt.Equal(want) {
		t.Errorf("started = %v, want %v", got.StartedAt, want)
	}
	// Only the first IPv4/IPv6 pair binding of 5432 is kept once per host port;
	// unpublished (null) and unusable bindings are skipped.
	wantPorts := []PublishedPort{
		{HostIP: "0.0.0.0", HostPort: 5432, ContainerPort: 5432, Proto: "tcp"},
		{HostIP: "127.0.0.1", HostPort: 6399, ContainerPort: 6379, Proto: "tcp"},
		{HostIP: "0.0.0.0", HostPort: 9000, ContainerPort: 9000, Proto: "udp"},
	}
	// The two 5432 bindings (0.0.0.0 and ::) are both recorded.
	all := append([]PublishedPort(nil), got.Published...)
	if len(all) != 4 {
		t.Errorf("published = %+v, want 4 bindings", all)
	}
	if !slices.Equal(all[:2], []PublishedPort{
		{HostIP: "0.0.0.0", HostPort: 5432, ContainerPort: 5432, Proto: "tcp"},
		{HostIP: "::", HostPort: 5432, ContainerPort: 5432, Proto: "tcp"},
	}) || !slices.Equal(all[2:], wantPorts[1:]) {
		t.Errorf("published = %+v", all)
	}
}

func TestContainerFromInspectDefaults(t *testing.T) {
	// `docker ps -q` only lists running containers, and the image digest is all
	// some runtimes report.
	got := containerFromInspect(dockerInspect{ID: "abc", Name: "/x", Image: "sha256:2222"})
	if got.State != "running" || got.Image != "sha256:2222" || !got.StartedAt.IsZero() || len(got.Published) != 0 {
		t.Errorf("got %+v", got)
	}
	if got.Published != nil {
		t.Error("Published should be nil (omitted) when nothing is published")
	}
	if got := containerFromInspect(dockerInspect{Name: "x"}); got.Name != "x" {
		t.Errorf("name without a slash = %q", got.Name)
	}
}

func TestSplitContainerPort(t *testing.T) {
	cases := map[string]struct {
		port  uint16
		proto string
	}{
		"80/tcp":       {80, "tcp"},
		"8080":         {8080, "tcp"},
		"53/udp":       {53, "udp"},
		"9000/tcp6":    {9000, "tcp6"},
		"70000/tcp":    {0, "tcp"},
		"abc":          {0, "tcp"},
		"":             {0, "tcp"},
		"80/":          {80, ""},
		"/tcp":         {0, "tcp"},
		"80/tcp/extra": {80, "tcp/extra"},
	}
	for key, want := range cases {
		port, proto := splitContainerPort(key)
		if port != want.port || proto != want.proto {
			t.Errorf("splitContainerPort(%q) = %d/%s, want %d/%s", key, port, proto, want.port, want.proto)
		}
	}
}

func TestParseDockerTime(t *testing.T) {
	if got := parseDockerTime("2026-12-17T01:02:03Z"); got.IsZero() || got.Year() != 2026 {
		t.Errorf("got %v", got)
	}
	if got := parseDockerTime("0001-01-01T00:00:00Z"); !got.IsZero() {
		t.Errorf("never started = %v, want zero", got)
	}
	if got := parseDockerTime("yesterday"); !got.IsZero() {
		t.Errorf("garbage = %v, want zero", got)
	}
}

func TestDockerLines(t *testing.T) {
	got := dockerLines([]byte("a\n\nb\r\n  c  \n"))
	if !slices.Equal(got, []string{"a", "b", "c"}) {
		t.Errorf("dockerLines = %q", got)
	}
	if got := dockerLines(nil); len(got) != 0 {
		t.Errorf("dockerLines(nil) = %q", got)
	}
}

func TestClassifyAddress(t *testing.T) {
	cases := map[string]addressClass{
		"*": addressWildcard, "": addressWildcard, "0.0.0.0": addressWildcard, "::": addressWildcard, "[::]": addressWildcard, "[*]": addressWildcard,
		"127.0.0.1": addressLoopback, "127.1.2.3": addressLoopback, "::1": addressLoopback, "[::1]": addressLoopback,
		"192.168.1.2": addressSpecific, "[fe80::1]": addressSpecific, "10.0.0.1": addressSpecific,
	}
	for address, want := range cases {
		if got := classifyAddress(address); got != want {
			t.Errorf("classifyAddress(%q) = %d, want %d", address, got, want)
		}
	}
}
