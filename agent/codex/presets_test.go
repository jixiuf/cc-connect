package codex

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/chenhg5/cc-connect/core"
)

func TestPresetsMetadataProcess(t *testing.T) {
	if os.Getenv("CC_PRESETS_HELPER") != "1" {
		return
	}
	scanner := bufio.NewScanner(os.Stdin)
	for _, method := range []string{"initialize", "initialized", "config/read"} {
		if !scanner.Scan() {
			os.Exit(2)
		}
		var req struct {
			ID     int            `json:"id"`
			Method string         `json:"method"`
			Params map[string]any `json:"params"`
		}
		if json.Unmarshal(scanner.Bytes(), &req) != nil || req.Method != method {
			os.Exit(3)
		}
		if method == "initialized" {
			continue
		}
		if method == "initialize" {
			fmt.Printf("{\"id\":%d,\"result\":{}}\n", req.ID)
			continue
		}
		wantCWD, _ := filepath.Abs(os.Getenv("CC_PRESETS_CWD"))
		if req.Params["cwd"] != wantCWD || req.Params["includeLayers"] != false || req.Params["excludeOrigins"] != true {
			os.Exit(4)
		}
		fmt.Printf("{\"id\":%d,\"result\":%s}\n", req.ID, os.Getenv("CC_PRESETS_RESPONSE"))
	}
	scanner.Scan()
}

func TestListPresetsReadsEffectiveConfigAndOrdersSlots(t *testing.T) {
	workDir := t.TempDir()
	bin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	response := `{"config":{"tui":{"presets":{"0":{"input":"last"},"2":{"input":"/status","label":"Status"},"1":{"input":"first"},"x":{"input":"ignored"},"3":{"input":"! unsafe"}}}}}`
	a := &Agent{
		cmd:          bin,
		workDir:      workDir,
		cliExtraArgs: []string{"-test.run=^TestPresetsMetadataProcess$", "--"},
		configEnv:    []string{"CC_PRESETS_HELPER=1", "CC_PRESETS_CWD=" + workDir, "CC_PRESETS_RESPONSE=" + response},
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	got, err := a.ListPresets(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := []core.Preset{{Slot: "1", Input: "first"}, {Slot: "2", Label: "Status", Input: "/status"}, {Slot: "0", Input: "last"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("presets = %#v, want %#v", got, want)
	}
}
