package tools_test

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
)

// IMAGE-BOOT-MODE: user.instance.create and user.instance.deploy send the optional firmware (bios or uefi) in the
// deploy body, refuse any other value before a call, and surface the panel's typed 422 refusal.
func firmwareMux(t *testing.T, bodies *[]map[string]any, mu *sync.Mutex) *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /cloud-service/instances", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]any{"success": true, "instance": map[string]any{"id": "i1"}})
	})
	deploy := func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		mu.Lock()
		*bodies = append(*bodies, body)
		mu.Unlock()
		writeJSON(w, 422, map[string]any{"success": false, "reason": "firmware_unsupported_by_image", "message": "This operating system image starts with BIOS firmware only. Choose BIOS, or pick another image."})
	}
	mux.HandleFunc("POST /instance/i1/deploy", deploy)
	return mux
}

func TestInstanceCreateAndDeploy_SendFirmwareInTheDeployBody(t *testing.T) {
	var mu sync.Mutex
	var bodies []map[string]any
	cs := connectSession(t, firmwareMux(t, &bodies, &mu))

	callTool(t, cs, "user.instance.create", map[string]any{"location_id": "l", "plan_id": "p", "image_id": "img", "firmware": "uefi"})
	callTool(t, cs, "user.instance.deploy", map[string]any{"id": "i1", "image_id": "img", "firmware": "bios"})
	callTool(t, cs, "user.instance.deploy", map[string]any{"id": "i1", "image_id": "img"})

	mu.Lock()
	defer mu.Unlock()
	if len(bodies) != 3 {
		t.Fatalf("want 3 deploy calls, got %d", len(bodies))
	}
	if bodies[0]["firmware"] != "uefi" {
		t.Errorf("create deploy body firmware = %v, want uefi", bodies[0]["firmware"])
	}
	if bodies[1]["firmware"] != "bios" {
		t.Errorf("deploy body firmware = %v, want bios", bodies[1]["firmware"])
	}
	if _, present := bodies[2]["firmware"]; present {
		t.Errorf("an omitted firmware must not be sent, got %v", bodies[2])
	}
}

func TestInstanceCreateAndDeploy_RefuseAnUnknownFirmwareBeforeAnyCall(t *testing.T) {
	var mu sync.Mutex
	var bodies []map[string]any
	cs := connectSession(t, firmwareMux(t, &bodies, &mu))

	for tool, args := range map[string]map[string]any{
		"user.instance.create": {"location_id": "l", "plan_id": "p", "image_id": "img", "firmware": "coreboot"},
		"user.instance.deploy": {"id": "i1", "image_id": "img", "firmware": "coreboot"},
	} {
		res := callTool(t, cs, tool, args)
		if !strings.Contains(resultText(t, res), "firmware must be bios or uefi") {
			t.Errorf("%s: want a firmware refusal, got %s", tool, resultText(t, res))
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if len(bodies) != 0 {
		t.Errorf("no deploy call may be made for an unknown firmware, got %d", len(bodies))
	}
}
