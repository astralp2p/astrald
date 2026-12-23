package tor

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/astralp2p/astrald/core/assets"
	"github.com/astralp2p/astrald/mod/tor/tc"
	"github.com/astralp2p/astrald/resources"
)

// scriptedTor serves a unix control socket whose PROTOCOLINFO METHODS list and ADD_ONION
// PrivateKey line are set by the test. It records each ADD_ONION line and each control
// connection that ends.
//
// note: startFakeTor answers ADD_ONION without a PrivateKey line and offers only METHODS=NULL.
type scriptedTor struct {
	methods    string
	privateKey string

	added  chan string
	closed chan struct{}

	mu    sync.Mutex
	conns []net.Conn
}

func startScriptedTor(t *testing.T, path, methods, privateKey string) *scriptedTor {
	t.Helper()

	l, err := net.Listen("unix", path)
	if err != nil {
		t.Fatalf("listen %v: %v", path, err)
	}

	st := &scriptedTor{
		methods:    methods,
		privateKey: privateKey,
		added:      make(chan string, 16),
		closed:     make(chan struct{}, 16),
	}

	t.Cleanup(func() {
		l.Close()
		st.mu.Lock()
		defer st.mu.Unlock()
		for _, c := range st.conns {
			c.Close()
		}
	})

	go func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			st.mu.Lock()
			st.conns = append(st.conns, conn)
			st.mu.Unlock()
			go st.serve(conn)
		}
	}()

	return st
}

func (st *scriptedTor) serve(conn net.Conn) {
	defer func() {
		conn.Close()
		st.closed <- struct{}{}
	}()

	r := bufio.NewReader(conn)
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimRight(line, "\r\n")

		reply := "250 OK\r\n"
		switch {
		case strings.HasPrefix(line, "PROTOCOLINFO"):
			reply = fmt.Sprintf("250-PROTOCOLINFO 1\r\n250-AUTH METHODS=%s\r\n250-VERSION Tor=\"0.4.8.13\"\r\n250 OK\r\n", st.methods)
		case strings.HasPrefix(line, "ADD_ONION"):
			st.added <- line
			reply = "250-ServiceID=" + testServiceID + "\r\n"
			if st.privateKey != "" {
				reply += "250-PrivateKey=" + st.privateKey + "\r\n"
			}
			reply += "250 OK\r\n"
		}
		if _, err = conn.Write([]byte(reply)); err != nil {
			return
		}
	}
}

// genKeyAssets serves a fixed tor.key read result and records the data root writes.
//
// why: the embedded nil interface satisfies assets.Assets without implementing it, so any
// method other than ReadData and WriteData panics.
type genKeyAssets struct {
	assets.Assets
	readErr  error
	writeErr error
	written  [][]byte
}

func (a *genKeyAssets) ReadData(string) ([]byte, error) { return nil, a.readErr }

func (a *genKeyAssets) WriteData(_ string, data []byte) error {
	a.written = append(a.written, bytes.Clone(data))
	return a.writeErr
}

// newGeneratingModule loads a module whose control socket is a unix socket path in a fresh
// directory, with a data root that holds no tor.key. Nothing listens on the path yet.
func newGeneratingModule(t *testing.T, a *genKeyAssets) (*Module, string) {
	t.Helper()

	dir := socketDir(t)
	controlPath := filepath.Join(dir, "control")
	targetPath := filepath.Join(dir, "onion.sock")

	mod := loadModule(t, "control_addr: unix:"+controlPath+"\nonion_target: unix:"+targetPath+"\n")
	mod.assets = a

	return mod, controlPath
}

// generatedKeyBytes is a deterministic 64-byte stand-in for an ED25519-V3 private key.
func generatedKeyBytes() Key {
	key := make(Key, 64)
	for i := range key {
		key[i] = byte(i)
	}
	return key
}

// TestGetPrivateKeyGeneratesAndStoresMissingKey: with no tor.key, the key Tor generates for a new
// onion service is returned and written to the data root once.
func TestGetPrivateKeyGeneratesAndStoresMissingKey(t *testing.T) {
	a := &genKeyAssets{readErr: resources.ErrNotFound}
	mod, controlPath := newGeneratingModule(t, a)
	want := generatedKeyBytes()
	st := startScriptedTor(t, controlPath, "NULL", "ED25519-V3:"+base64.StdEncoding.EncodeToString(want))

	key, err := mod.getPrivateKey()
	if err != nil {
		t.Fatalf("getPrivateKey: %v", err)
	}
	if !bytes.Equal(key, want) {
		t.Errorf("getPrivateKey = %x, want %x", key, want)
	}
	if len(a.written) != 1 || !bytes.Equal(a.written[0], want) {
		t.Errorf("WriteData calls = %x, want one write of %x", a.written, want)
	}

	select {
	case line := <-st.added:
		if !strings.HasPrefix(line, "ADD_ONION "+tc.KeyNewV3+" ") {
			t.Errorf("ADD_ONION line = %q, want a request for a new ED25519-V3 key", line)
		}
	default:
		t.Error("Tor was not asked to register an onion service")
	}
}

// TestGetPrivateKeyWithoutTorWritesNothing: when the key is missing and the control port is
// unreachable, the error is returned and no key is stored.
func TestGetPrivateKeyWithoutTorWritesNothing(t *testing.T) {
	a := &genKeyAssets{readErr: resources.ErrNotFound}
	mod, _ := newGeneratingModule(t, a)

	key, err := mod.getPrivateKey()
	if err == nil {
		t.Fatal("getPrivateKey succeeded with no Tor control port")
	}
	if key != nil {
		t.Errorf("getPrivateKey key = %x, want nil", key)
	}
	if len(a.written) != 0 {
		t.Errorf("WriteData calls = %x, want none", a.written)
	}
}

// TestGetPrivateKeySaveFailureReturnsKeyAndError: a failed write returns the generated key
// together with the write error, so the caller can run the service but knows the key is lost.
func TestGetPrivateKeySaveFailureReturnsKeyAndError(t *testing.T) {
	errWrite := errors.New("disk full")
	a := &genKeyAssets{readErr: resources.ErrNotFound, writeErr: errWrite}
	mod, controlPath := newGeneratingModule(t, a)
	want := generatedKeyBytes()
	startScriptedTor(t, controlPath, "NULL", "ED25519-V3:"+base64.StdEncoding.EncodeToString(want))

	key, err := mod.getPrivateKey()
	if !errors.Is(err, errWrite) {
		t.Fatalf("getPrivateKey error = %v, want %v", err, errWrite)
	}
	if !bytes.Equal(key, want) {
		t.Errorf("getPrivateKey = %x, want %x", key, want)
	}
}

// TestControlRejectsDaemonWithoutSupportedAuth: a control port that offers only COOKIE is
// refused, and the node closes the connection it opened.
func TestControlRejectsDaemonWithoutSupportedAuth(t *testing.T) {
	mod, controlPath := newGeneratingModule(t, &genKeyAssets{})
	st := startScriptedTor(t, controlPath, "COOKIE", "")

	ctl, err := mod.torServer.control()
	if err == nil || !strings.Contains(err.Error(), "no supported auth method") {
		t.Fatalf("control error = %v, want one containing %q", err, "no supported auth method")
	}
	if ctl != nil {
		t.Error("control returned a Control with the error")
	}

	select {
	case <-st.closed:
	case <-time.After(5 * time.Second):
		t.Error("the control connection stayed open after the failed authentication")
	}
}
