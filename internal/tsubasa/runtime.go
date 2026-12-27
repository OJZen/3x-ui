package tsubasa

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"gorm.io/gorm"

	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
)

const (
	stateDir = "/var/lib/x-ui/tsubasa"
	unit     = "x-ui-tsubasa.service"
)

type peerStats struct {
	Sessions int   `json:"sessions"`
	Up       int64 `json:"bytes_from_client"`
	Down     int64 `json:"bytes_to_client"`
}

type observation struct {
	inboundID int
	status    model.TsubasaStatus
}

var (
	reconciling sync.Mutex
	latest      atomic.Pointer[observation]

	// No network listener is used for this unauthenticated upstream control API.
	controlClient = http.Client{
		Timeout: 2 * time.Second,
		Transport: &http.Transport{
			DisableKeepAlives: true,
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return (&net.Dialer{}).DialContext(ctx, "unix", filepath.Join(stateDir, "control.sock"))
			},
		},
	}
	appliedPeers     string
	coreMayBeRunning bool
)

func Status(inbound *model.Inbound) *model.TsubasaStatus {
	if inbound.Protocol != model.Tsubasa {
		return nil
	}
	if runtime.GOOS != "linux" {
		return &model.TsubasaStatus{State: "unsupported"}
	}
	return observedStatus(inbound, latest.Load())
}

func observedStatus(inbound *model.Inbound, current *observation) *model.TsubasaStatus {
	if current != nil && current.inboundID == inbound.Id {
		snapshot := current.status
		observedEnabled := snapshot.State != "stopped"
		if snapshot.State == "error" || inbound.Enable == observedEnabled {
			return &snapshot
		}
	}
	return &model.TsubasaStatus{State: "pending"}
}

// Stop is used on full panel shutdown, including with an older installed unit.
func Stop(ctx context.Context) error {
	if runtime.GOOS != "linux" {
		return nil
	}
	reconciling.Lock()
	defer reconciling.Unlock()
	latest.Store(nil)
	return stopConfigured(ctx, stateDir)
}

// Reconcile reads committed panel state and brings the independently managed
// service into agreement. Neither client edits nor restarts go through Xray.
func Reconcile(parent context.Context, db *gorm.DB) (bool, error) {
	if runtime.GOOS != "linux" || db == nil || !reconciling.TryLock() {
		return false, nil
	}
	defer reconciling.Unlock()
	ctx, cancel := context.WithTimeout(parent, 20*time.Second)
	defer cancel()

	var rows []model.Inbound
	if err := db.WithContext(ctx).Where("protocol = ? AND node_id IS NULL", model.Tsubasa).
		Limit(2).Find(&rows).Error; err != nil {
		return false, err
	}
	if len(rows) == 0 {
		latest.Store(nil)
		return false, stopConfigured(ctx, stateDir)
	}
	inbound := &rows[0]
	state := model.TsubasaStatus{State: "error"}
	defer func() { latest.Store(&observation{inboundID: inbound.Id, status: state}) }()
	if len(rows) != 1 {
		return false, errors.Join(errors.New("only one local Tsubasa inbound is supported"), stopConfigured(ctx, stateDir))
	}
	if !inbound.Enable {
		if err := stopConfigured(ctx, stateDir); err != nil {
			return false, err
		}
		state.State = "stopped"
		return false, nil
	}
	config, err := ParseConfig(inbound)
	if err != nil {
		return false, errors.Join(err, stopConfigured(ctx, stateDir))
	}
	peers, changed, err := reconcilePeers(ctx, db, inbound.Id)
	if err != nil {
		return false, errors.Join(err, stopConfigured(ctx, stateDir))
	}
	if len(peers) == 0 {
		if err := stopConfigured(ctx, stateDir); err != nil {
			return changed, err
		}
		state.State = "waiting"
		return changed, nil
	}
	users, err := apply(ctx, stateDir, config, peers)
	if err != nil {
		return changed, err
	}
	state.State = "running"
	for _, user := range users {
		state.Sessions += user.Sessions
		state.Up += user.Up
		state.Down += user.Down
	}
	return changed, nil
}

func stopConfigured(ctx context.Context, dir string) error {
	files := []string{"applied-server", "peers.toml", "control.sock", "server.toml"}
	if !coreMayBeRunning {
		var present bool
		for _, file := range files {
			if _, err := os.Lstat(filepath.Join(dir, file)); err == nil {
				present = true
				break
			} else if !os.IsNotExist(err) {
				return err
			}
		}
		if !present {
			return nil
		}
	}
	if err := stopCore(ctx); err != nil {
		return err
	}
	for _, file := range files {
		if err := os.Remove(filepath.Join(dir, file)); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}

func stopCore(ctx context.Context) error {
	appliedPeers = ""
	coreMayBeRunning = true
	if err := systemctl(ctx, "stop"); err != nil {
		return err
	}
	coreMayBeRunning = false
	return nil
}

func stopFailedApply(err error) error {
	// An unsuccessful reconfiguration must not keep serving revoked peers.
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	return errors.Join(err, stopCore(ctx))
}

func apply(ctx context.Context, dir string, config Config, peers []model.TsubasaPeer) ([]peerStats, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, stopFailedApply(err)
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return nil, stopFailedApply(err)
	}
	if !info.IsDir() || info.Mode().Perm() != 0o700 {
		return nil, stopFailedApply(errors.New("Tsubasa state directory must be a private directory with mode 0700"))
	}
	peerText := config.peersConfig(peers)
	serverText := config.serverConfig(dir)
	appliedPath := filepath.Join(dir, "applied-server")
	serverDigest := fmt.Sprintf("%x", sha256.Sum256([]byte(serverText)))
	lastApplied, _ := os.ReadFile(appliedPath)
	updateErr := applyFiles(dir, serverText, peerText)
	var users []peerStats
	if updateErr == nil {
		// An interruption between saving the files and restarting must not
		// leave a running process with its previous listener or tunnel.
		users, updateErr = applyControl(ctx, string(lastApplied) != serverDigest, peerText)
	}
	if updateErr == nil && string(lastApplied) != serverDigest {
		_, updateErr = writeConfig(appliedPath, serverDigest)
	}
	if updateErr != nil {
		if ctx.Err() != nil && string(lastApplied) == serverDigest && appliedPeers == peerText {
			return nil, updateErr
		}
		return nil, stopFailedApply(updateErr)
	}
	appliedPeers = peerText
	coreMayBeRunning = true
	return users, nil
}

func applyFiles(dir, server, peers string) error {
	if _, err := writeConfig(filepath.Join(dir, "peers.toml"), peers); err != nil {
		return err
	}
	_, err := writeConfig(filepath.Join(dir, "server.toml"), server)
	return err
}

func applyControl(ctx context.Context, serverChanged bool, peers string) ([]peerStats, error) {
	if serverChanged {
		if err := systemctl(ctx, "restart"); err != nil {
			return nil, err
		}
		return waitForUsers(ctx)
	}
	users, err := readUsers(ctx)
	if err != nil {
		if err := systemctl(ctx, "start"); err != nil {
			return nil, err
		}
		if _, err := waitForUsers(ctx); err != nil {
			return nil, err
		}
	}
	if err != nil || appliedPeers != peers {
		if err := control(ctx, http.MethodPost, "/v1/reload", nil); err != nil {
			return nil, err
		}
		return readUsers(ctx)
	}
	return users, nil
}

func waitForUsers(ctx context.Context) ([]peerStats, error) {
	ready, cancel := context.WithTimeout(ctx, 7*time.Second)
	defer cancel()
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()
	for {
		users, err := readUsers(ready)
		if err == nil {
			return users, nil
		}
		select {
		case <-ready.Done():
			return nil, fmt.Errorf("Tsubasa control socket did not become ready: %w", err)
		case <-ticker.C:
		}
	}
}

func readUsers(ctx context.Context) ([]peerStats, error) {
	var users []peerStats
	if err := control(ctx, http.MethodGet, "/v1/users", &users); err != nil {
		return nil, err
	}
	// The control socket opens before the UDP listener registers its peers.
	if len(users) == 0 {
		return nil, errors.New("Tsubasa has not registered any peers on its UDP listener")
	}
	return users, nil
}

func control(ctx context.Context, method, path string, output any) error {
	req, err := http.NewRequestWithContext(ctx, method, "http://tsubasa"+path, nil)
	if err != nil {
		return err
	}
	resp, err := controlClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		// Upstream's error body can echo rejected configuration fields.
		return fmt.Errorf("Tsubasa %s returned HTTP %d", path, resp.StatusCode)
	}
	if output != nil {
		return json.NewDecoder(io.LimitReader(resp.Body, 128<<10)).Decode(output)
	}
	return nil
}

func systemctl(ctx context.Context, action string) error {
	call, cancel := context.WithTimeout(ctx, 22*time.Second)
	defer cancel()
	if err := exec.CommandContext(call, "systemctl", action, unit).Run(); err != nil {
		return fmt.Errorf("systemctl %s %s: %w", action, unit, err)
	}
	return nil
}

func writeConfig(path, content string) (bool, error) {
	current, err := os.ReadFile(path)
	if err == nil && string(current) == content {
		return false, nil
	}
	if err != nil && !os.IsNotExist(err) {
		return false, err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tsubasa-*")
	if err != nil {
		return false, err
	}
	defer os.Remove(tmp.Name())
	_, writeErr := tmp.WriteString(content)
	if err := errors.Join(writeErr, tmp.Close()); err != nil {
		return false, err
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return false, err
	}
	return true, nil
}
