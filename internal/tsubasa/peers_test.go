package tsubasa

import (
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
)

type controlTransportFunc func(*http.Request) (*http.Response, error)

func (f controlTransportFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestClientChangesReloadTheRunningCore(t *testing.T) {
	savedClient, savedPeers := controlClient, appliedPeers
	t.Cleanup(func() { controlClient, appliedPeers = savedClient, savedPeers })
	appliedPeers = "original"
	var calls []string
	controlClient = http.Client{
		Transport: controlTransportFunc(func(req *http.Request) (*http.Response, error) {
			calls = append(calls, req.Method+" "+req.URL.Path)
			return &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(strings.NewReader(`[{"sessions":2,"bytes_from_client":8,"bytes_to_client":12}]`)),
			}, nil
		}),
	}
	users, err := applyControl(t.Context(), false, "changed")
	want := []string{"GET /v1/users", "POST /v1/reload", "GET /v1/users"}
	if err != nil || !slices.Equal(calls, want) || len(users) != 1 ||
		users[0] != (peerStats{Sessions: 2, Up: 8, Down: 12}) {
		t.Fatalf("hot reload calls = %v, stats = %v, error = %v", calls, users, err)
	}
}

func TestWaitForUsersWaitsForUDPRegistration(t *testing.T) {
	savedClient := controlClient
	t.Cleanup(func() { controlClient = savedClient })
	calls := 0
	controlClient = http.Client{
		Transport: controlTransportFunc(func(req *http.Request) (*http.Response, error) {
			calls++
			body := `[]`
			if calls > 1 {
				body = `[{"name":"client-1","sessions":0}]`
			}
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
		}),
	}
	users, err := waitForUsers(t.Context())
	if err != nil || calls != 2 || len(users) != 1 || users[0].Sessions != 0 {
		t.Fatalf("readiness: calls = %d, users = %v, error = %v", calls, users, err)
	}
}

func TestDisabledInboundStatusWaitsForStop(t *testing.T) {
	inbound := &model.Inbound{Id: 1, Protocol: model.Tsubasa}
	for observed, want := range map[string]string{"running": "pending", "waiting": "pending", "stopped": "stopped", "error": "error"} {
		current := &observation{inboundID: 1, status: model.TsubasaStatus{State: observed}}
		if got := observedStatus(inbound, current).State; got != want {
			t.Errorf("disabled inbound with %q reports %q, want %q", observed, got, want)
		}
	}
}

func TestManagedCoreStopsWhenStateUnavailable(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a shell script in place of systemctl")
	}
	bin := t.TempDir()
	script := "#!/bin/sh\nprintf '%s\\n' \"$*\" >> \"$TSUBASA_STOP_LOG\"\n"
	if err := os.WriteFile(filepath.Join(bin, "systemctl"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	savedPeers, savedRunning := appliedPeers, coreMayBeRunning
	t.Cleanup(func() { appliedPeers, coreMayBeRunning = savedPeers, savedRunning })
	assertStopped := func(t *testing.T, log string) {
		t.Helper()
		calls, err := os.ReadFile(log)
		if err != nil || string(calls) != "stop "+unit+"\n" || coreMayBeRunning || appliedPeers != "" {
			t.Fatalf("stop calls = %q, running = %t, remaining peer state = %t, read error = %v", calls, coreMayBeRunning, appliedPeers != "", err)
		}
	}
	t.Run("directory is no longer private", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.Chmod(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		log := filepath.Join(t.TempDir(), "systemctl.log")
		t.Setenv("TSUBASA_STOP_LOG", log)
		appliedPeers, coreMayBeRunning = "previous peer list", true
		if _, err := apply(t.Context(), dir, Config{}, nil); err == nil || !strings.Contains(err.Error(), "0700") {
			t.Fatalf("apply should report invalid directory permissions, got %v", err)
		}
		assertStopped(t, log)
	})
	t.Run("files disappeared before stopping", func(t *testing.T) {
		dir := t.TempDir()
		log := filepath.Join(dir, "systemctl.log")
		t.Setenv("TSUBASA_STOP_LOG", log)
		appliedPeers, coreMayBeRunning = "previous peer list", true
		if err := stopConfigured(t.Context(), filepath.Join(dir, "missing")); err != nil {
			t.Fatal(err)
		}
		assertStopped(t, log)
	})
}

func TestPeerCredentialsFollowAttachment(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err := db.AutoMigrate(&model.ClientRecord{}, &model.ClientInbound{}, &model.TsubasaPeer{}); err != nil {
		t.Fatal(err)
	}
	exec := func(sql string, params ...any) {
		t.Helper()
		if err := db.Exec(sql, params...).Error; err != nil {
			t.Fatal(err)
		}
	}
	exec("INSERT INTO clients (id, email, enable) VALUES (1, 'first', true), (2, 'second', true)")
	exec("INSERT INTO client_inbounds (inbound_id, client_id, incarnation) VALUES (1, 1, 'a'), (1, 2, 'b')")

	initial, changed, err := reconcilePeers(t.Context(), db, 1)
	if err != nil || !changed || len(initial) != 2 {
		t.Fatalf("initial peer count = %d, changed = %t, error = %v", len(initial), changed, err)
	}
	if initial[0].Slot == initial[1].Slot || initial[0].Password == initial[1].Password {
		t.Fatal("two peers received the same address or password")
	}
	exec("UPDATE clients SET email = 'renamed', enable = false WHERE id = 1")
	active, changed, err := reconcilePeers(t.Context(), db, 1)
	if err != nil || changed || !slices.Equal(active, initial[1:]) {
		t.Fatal("disabling a peer must preserve the other peer")
	}
	if _, ok := PeerForLink(db, 1, "renamed"); ok {
		t.Fatal("disabled peer still has a share link")
	}
	exec("UPDATE clients SET enable = true WHERE id = 1")
	if peer, ok := PeerForLink(db, 1, "renamed"); !ok || peer != initial[0] {
		t.Fatal("renaming or disabling a client changed its attachment credential")
	}
	exec("UPDATE client_inbounds SET incarnation = 'reattached' WHERE client_id = 1")
	if _, ok := PeerForLink(db, 1, "renamed"); ok {
		t.Fatal("reattached client inherited a link from an old attachment")
	}
	active, changed, err = reconcilePeers(t.Context(), db, 1)
	if err != nil || !changed || len(active) != 2 || active[0].Password == initial[0].Password || active[1] != initial[1] {
		t.Fatal("reattaching must reissue only the affected peer's password")
	}
}

func TestGatewayConfigAndShareLink(t *testing.T) {
	in := &model.Inbound{Port: 15300, Settings: `{"tunAddress":"10.153.0.1/24"}`}
	config, err := ParseConfig(in)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(config.serverConfig("/var/lib/x-ui/tsubasa"), "\nfec = true\n") {
		t.Fatal("server config must enable FEC to match Yamabiko's default")
	}
	peer := model.TsubasaPeer{ClientID: 42, Slot: 7, Password: "password+for@test"}
	toml := config.peersConfig([]model.TsubasaPeer{peer})
	if !strings.Contains(toml, "[client-42]") || !strings.Contains(toml, `ips = ["10.153.0.7"]`) {
		t.Fatal("incorrect peer configuration")
	}
	link, err := url.Parse(config.Link(peer, "::1", 15300, "Test / peer"))
	if err != nil {
		t.Fatal(err)
	}
	if link.Scheme != "tsubasa" || link.User.Username() != peer.Password ||
		link.Host != "[::1]:15300" || link.Query().Get("ip") != "10.153.0.7/24" ||
		link.Fragment != "Test / peer" {
		t.Fatal("share link does not encode the configured peer")
	}
	for _, endpoint := range []string{"8.8.8.1/24", "10.153.0.2/24", "10.153.0.1/16", "::1/128"} {
		in.Settings = `{"tunAddress":"` + endpoint + `"}`
		if _, err := ParseConfig(in); err == nil {
			t.Errorf("accepted invalid private gateway %q", endpoint)
		}
	}
}
