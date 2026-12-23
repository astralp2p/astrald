package log

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/astralp2p/astral-go/astral"
	alog "github.com/astralp2p/astral-go/astral/log"
	"github.com/astralp2p/astrald/core/assets"
	"github.com/astralp2p/astrald/mod/log/views"
	"github.com/astralp2p/astrald/resources"
)

// restoreLoadGlobals returns the process-wide state Loader.Load writes to what
// the test found. note: the identity view has no unset, so cleanup installs the
// plain one; the query and entry views are what Load installs already.
func restoreLoadGlobals(t *testing.T) {
	t.Helper()

	hidden := views.HideOrigin.Get()
	t.Cleanup(func() {
		views.HideOrigin.Set(hidden)
		views.UseIdentityView()
	})
}

// newLoadAssets returns assets over res with log.yaml set to yaml; an empty
// yaml leaves the file absent.
func newLoadAssets(t *testing.T, res resources.Resources, yaml string) assets.Assets {
	t.Helper()

	if yaml != "" {
		if err := res.Write("log.yaml", []byte(yaml)); err != nil {
			t.Fatal(err)
		}
	}

	a, err := assets.NewCoreAssets(res)
	if err != nil {
		t.Fatal(err)
	}

	return a
}

// newFileRes returns FileResources over a fresh root, with the data root apart
// from the config root as a node run with -root has it.
func newFileRes(t *testing.T) (res *resources.FileResources, dataRoot string) {
	t.Helper()

	root := t.TempDir()
	res, err := resources.NewFileResources(filepath.Join(root, "config"), true)
	if err != nil {
		t.Fatal(err)
	}

	dataRoot = filepath.Join(root, "data")
	if err := os.MkdirAll(dataRoot, 0750); err != nil {
		t.Fatal(err)
	}
	if err := res.SetDataRoot(dataRoot); err != nil {
		t.Fatal(err)
	}

	return res, dataRoot
}

// newStdoutCapturedLogger returns a root logger whose console writer is a pipe,
// and a function that flushes the logger and returns what reached the console.
// why: the logger's filter is only observable on its console output, and the
// writer is fixed to os.Stdout when the logger is constructed.
func newStdoutCapturedLogger(t *testing.T, id *astral.Identity) (*alog.Logger, func() string) {
	t.Helper()

	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}

	prev := os.Stdout
	os.Stdout = w
	logger := alog.New(id)
	os.Stdout = prev

	return logger, func() string {
		logger.Close()
		w.Close()

		out, err := io.ReadAll(r)
		r.Close()
		if err != nil {
			t.Fatal(err)
		}

		return string(out)
	}
}

func TestLoaderLoadRejectsUnknownConfigKey(t *testing.T) {
	restoreLoadGlobals(t)

	id := testIdentity()
	a := newLoadAssets(t, resources.NewMemResources(), "no_such_key: 1\n")

	mod, err := Loader{}.Load(stubNode{id: id}, a, alog.New(id))
	if err == nil {
		t.Fatal("Load accepted a log.yaml with an unknown key")
	}
	if !strings.Contains(err.Error(), "log.yaml") {
		t.Fatalf("Load error = %q, want it to name log.yaml", err)
	}
	if mod != nil {
		t.Fatalf("Load returned module %v with the error", mod)
	}
}

func TestLoaderLoadDefaultsWithoutConfigFile(t *testing.T) {
	restoreLoadGlobals(t)

	id := testIdentity()
	logger, console := newStdoutCapturedLogger(t, id)

	core, err := Loader{}.Load(stubNode{id: id}, newLoadAssets(t, resources.NewMemResources(), ""), logger)
	if err != nil {
		t.Fatal(err)
	}

	mod, ok := core.(*Module)
	if !ok {
		t.Fatalf("Load returned %T, want *Module", core)
	}

	if got := mod.String(); got != "log" {
		t.Errorf("String() = %q, want %q", got, "log")
	}
	if cfg := &mod.config; !cfg.File || cfg.FileMaxSize != DefaultFileMaxSize || cfg.FileMaxFiles != DefaultFileMaxFiles {
		t.Errorf("config = file %v size %v files %v, want the defaults", cfg.File, cfg.FileMaxSize, cfg.FileMaxFiles)
	}
	if got := views.HideOrigin.Get(); !got.IsEqual(id) {
		t.Errorf("HideOrigin = %v, want the node identity", got)
	}

	// why: the console shows what the module's filter lets through, so the
	// entry above the default level proves the filter reached the logger.
	logger.Log("shown-marker")
	logger.Logv(DefaultLogLevel+1, "hidden-marker")

	out := console()
	if !strings.Contains(out, "shown-marker") {
		t.Errorf("console lacks the entry at level 0: %q", out)
	}
	if strings.Contains(out, "hidden-marker") {
		t.Errorf("console holds the entry at level %d: %q", DefaultLogLevel+1, out)
	}
}

func TestLoaderLoadReadsFileFieldsFromConfig(t *testing.T) {
	restoreLoadGlobals(t)

	res, dataRoot := newFileRes(t)
	a := newLoadAssets(t, res, "file: false\nfile_max_size: 4096\nfile_max_files: 2\n")
	id := testIdentity()

	core, err := Loader{}.Load(stubNode{id: id}, a, alog.New(id))
	if err != nil {
		t.Fatal(err)
	}

	cfg := &core.(*Module).config
	if cfg.File || cfg.FileMaxSize != 4096 || cfg.FileMaxFiles != 2 {
		t.Errorf("config = file %v size %v files %v, want file false size 4096 files 2", cfg.File, cfg.FileMaxSize, cfg.FileMaxFiles)
	}

	// why: file false is the node that keeps nothing on disk.
	if dir := filepath.Join(dataRoot, logDirName); pathExists(dir) {
		t.Errorf("%v exists with file off", dir)
	}
}

func TestLoaderLoadOpensLogFileOverFileResources(t *testing.T) {
	restoreLoadGlobals(t)

	res, dataRoot := newFileRes(t)
	id := testIdentity()

	if _, err := (Loader{}).Load(stubNode{id: id}, newLoadAssets(t, res, ""), alog.New(id)); err != nil {
		t.Fatal(err)
	}

	if names := logFileNames(t, filepath.Join(dataRoot, logDirName)); len(names) != 1 {
		t.Fatalf("logs directory holds %d files, want 1: %v", len(names), names)
	}
}

func TestAddLogFileSkipsMemoryResources(t *testing.T) {
	id := testIdentity()
	logger := alog.New(id)
	sink := &countingSink{got: make(chan *alog.Entry, 4)}
	logger.AddLogger(sink)

	var config Config
	config.setDefaults()

	addLogFile(logger, id, resources.NewMemResources(), &config)

	// why: a failure is logged as an entry, which the sink receives
	// synchronously, so an empty sink means none was logged.
	if n := len(sink.got); n != 0 {
		t.Fatalf("addLogFile logged %d entries over memory resources, want 0", n)
	}
}

func TestAddLogFileLogsCreateFailure(t *testing.T) {
	res, dataRoot := newFileRes(t)

	// why: a regular file where the data root should be fails MkdirAll.
	if err := os.Remove(dataRoot); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dataRoot, []byte("x"), 0640); err != nil {
		t.Fatal(err)
	}

	id := testIdentity()
	logger := alog.New(id)
	sink := &countingSink{got: make(chan *alog.Entry, 4)}
	logger.AddLogger(sink)

	var config Config
	config.setDefaults()

	addLogFile(logger, id, res, &config)

	select {
	case e := <-sink.got:
		if text := entryText(e); !strings.Contains(text, "cannot create log file") {
			t.Fatalf("logged %q, want it to say %q", text, "cannot create log file")
		}
	default:
		t.Fatal("addLogFile logged nothing for a data root that is a regular file")
	}
}

func TestModuleRunReturnsOnCancelledContext(t *testing.T) {
	ctx, cancel := astral.NewContext(nil).WithCancel()
	cancel()

	if err := (&Module{}).Run(ctx); err != nil {
		t.Fatalf("Run = %v, want nil", err)
	}
}

func TestModuleRouterIsTheModuleRouter(t *testing.T) {
	mod := &Module{}

	if got := mod.Router(); got != astral.Router(&mod.router) {
		t.Fatalf("Router() = %v, want the module's own router", got)
	}
}

func pathExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}
