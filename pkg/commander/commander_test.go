// Package commander_test contains integration and unit tests for the
// commander, config, interfaces, device, and emulator packages.
package commander_test

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"gitlab.com/keckxde/loupedeck-commander-go/pkg/commander"
	"gitlab.com/keckxde/loupedeck-commander-go/pkg/config"
	"gitlab.com/keckxde/loupedeck-commander-go/pkg/device"
	"gitlab.com/keckxde/loupedeck-commander-go/pkg/emulator"
	"gitlab.com/keckxde/loupedeck-commander-go/pkg/interfaces"
)

// resolveTestRepoRoot locates the repository root containing config/config.yaml
// relative to the pkg/commander test directory.
func resolveTestRepoRoot(t *testing.T) string {
	t.Helper()
	abs, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(abs, "config/config.yaml")); err != nil {
		t.Fatalf("could not locate config/config.yaml in %s: %v", abs, err)
	}
	return abs
}

// TestUtilsAndColorHelpers verifies value clamping arithmetic, color
// inversion/darkening, and template formatting helpers in pkg/config.
func TestUtilsAndColorHelpers(t *testing.T) {
	if got := config.CalcDelta(95, 10, 0, 100); got != 100 {
		t.Fatalf("expected CalcDelta overflow to clamp to 100, got %v", got)
	}
	if got := config.CalcDelta(5, -10, 0, 100); got != 0 {
		t.Fatalf("expected CalcDelta underflow to clamp to 0, got %v", got)
	}
	if got := config.InvertColor("#00ff00"); got != "#ff00ff" {
		t.Fatalf("expected InvertColor(#00ff00) == #ff00ff, got %s", got)
	}
	if got := config.DarkerColor("#00ff00", 0.5); got != "#008000" {
		t.Fatalf("expected DarkerColor(#00ff00, 0.5) == #008000, got %s", got)
	}
	tpl := config.FormatTemplate("ns=1;s=saph.kvm.in{key}.Connection", map[string]any{"key": 3})
	if tpl != "ns=1;s=saph.kvm.in3.Connection" {
		t.Fatalf("unexpected FormatTemplate result: %s", tpl)
	}
}

// TestConfigValidatorAndAutoFix verifies validation of config/config.yaml and
// automatic repair of legacy profile structures via config.AutoFixProfileData.
func TestConfigValidatorAndAutoFix(t *testing.T) {
	repoRoot := resolveTestRepoRoot(t)
	report := config.ValidateAppConfigFile("config/config.yaml", repoRoot)
	if !report.Valid {
		t.Fatalf("expected config/config.yaml to be valid, got errors: %+v", report.Errors)
	}
	if report.Summary.ProfileCount != 2 {
		t.Fatalf("expected 2 profiles, got %d", report.Summary.ProfileCount)
	}

	legacyProfile := map[string]any{
		"profile":    "Legacy Test",
		"parameters": map[string]any{"hostname": "127.0.0.1"},
		"touch": map[string]any{
			"center": map[string]any{
				"0": map[string]any{
					"text":    "LegacyText",
					"default": "off",
					"states": map[string]any{
						"off": map[string]any{
							"color":     "#112233",
							"textcolor": "#ffffff",
						},
					},
				},
			},
		},
	}
	fixRes := config.AutoFixProfileData(legacyProfile)
	if len(fixRes.FixesApplied) < 3 {
		t.Fatalf("expected at least 3 auto-fixes, got %v", fixRes.FixesApplied)
	}
}

// TestShellAndHttpSanitization verifies that shell metacharacters are stripped
// from template-substituted values during dry-run command execution.
func TestShellAndHttpSanitization(t *testing.T) {
	var lastActivity interfaces.ActivityEntry
	sh := interfaces.NewSHELLif()
	sh.SetDryRun(true)
	sh.SetActivityEmitter(func(e interfaces.ActivityEntry) {
		lastActivity = e
	})

	opts := map[string]any{
		"id":    "touch-0",
		"key":   "0",
		"state": "on",
		"min":   0,
		"max":   100,
		"color": "#000000",
		"image": "",
		"value": "hello; rm -rf /",
	}
	_, err := sh.Call("echo {value}", opts)
	if err != nil {
		t.Fatal(err)
	}
	if lastActivity.Formatted != "echo hello rm -rf /" {
		t.Fatalf("expected shell metacharacters to be stripped, got %q", lastActivity.Formatted)
	}
}

// TestHandlerProfileSwitchingAndOPCUASubscriptionUpdate tests profile LED
// initialization, simulated OPC UA node updates, screen rendering updates, and
// physical button profile switching against an emulated device.
func TestHandlerProfileSwitchingAndOPCUASubscriptionUpdate(t *testing.T) {
	repoRoot := resolveTestRepoRoot(t)
	cfgPath := filepath.Join(repoRoot, "config/config.yaml")

	emu := device.NewEmulatedLoupedeckDevice(device.EmulatedDeviceOptions{Model: "live"})
	handler, err := commander.NewBaseLoupeDeckHandler(cfgPath, commander.HandlerOptions{
		Device:     emu,
		Emulate:    true,
		DryRun:     true,
		ExitOnStop: false,
		BaseDir:    repoRoot,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer handler.Stop()

	if err := handler.Start(); err != nil {
		t.Fatal(err)
	}

	snap := handler.GetSnapshot()
	if snap["currentProfile"] != 0 {
		t.Fatalf("expected initial profile 0, got %v", snap["currentProfile"])
	}

	// Physical button 1 corresponds to profile 0 (active -> green rgba(0, 255, 0)), button 2 to profile 1 (inactive -> blue rgba(0, 0, 85))
	devSnap := emu.GetSnapshot()
	btnColors := devSnap["buttonColors"].(map[string]string)
	if btnColors["1"] != "rgba(0, 255, 0)" {
		t.Fatalf("expected button 1 LED to be rgba(0, 255, 0), got %q", btnColors["1"])
	}
	if btnColors["2"] != "rgba(0, 0, 85)" {
		t.Fatalf("expected button 2 LED to be rgba(0, 0, 85), got %q", btnColors["2"])
	}

	// Simulate OPC UA node change on profile 0 (lights): ns=2;s=Home.Lights.LivingRoom.State -> "1"
	beforeCenterURL := emu.GetScreenDataURL("center")
	pushed := handler.Ifaces.OPCUA.SimulateNodeValue("ns=2;s=Home.Lights.LivingRoom.State", "1")
	if len(pushed) == 0 {
		t.Fatalf("expected SimulateNodeValue to notify at least 1 button")
	}
	handler.UpdateScreens(false)
	afterCenterURL := emu.GetScreenDataURL("center")
	if beforeCenterURL == afterCenterURL {
		t.Fatalf("expected center screen dataURL to update after OPC UA state change")
	}

	snapAfter := handler.GetSnapshot()
	fields := snapAfter["fields"].(map[string]any)
	centerField := fields["center"].(map[string]any)
	btn0 := centerField["0"].(map[string]any)
	if btn0["currentState"] != "1" {
		t.Fatalf("expected center button 0 state to be '1', got %v", btn0["currentState"])
	}

	// Switch to profile 1 (sockets) via physical button 2 press
	emu.TriggerButtonDown(2)
	emu.TriggerButtonUp(2)
	handler.UpdateScreens(false)

	if handler.CurrentProfile != 1 {
		t.Fatalf("expected CurrentProfile == 1 after pressing button 2, got %d", handler.CurrentProfile)
	}
	devSnap2 := emu.GetSnapshot()
	btnColors2 := devSnap2["buttonColors"].(map[string]string)
	if btnColors2["2"] != "rgba(0, 255, 0)" {
		t.Fatalf("expected button 2 LED to be rgba(0, 255, 0) on profile 1, got %q", btnColors2["2"])
	}
}

// TestEmulatorServerEndpoints starts the emulator HTTP server on an ephemeral
// port and verifies GET /api/state and POST /api/opcua/simulate behavior.
func TestEmulatorServerEndpoints(t *testing.T) {
	repoRoot := resolveTestRepoRoot(t)
	dryRun := true
	srv, err := emulator.StartEmulatorServer(emulator.ServerOptions{
		Config:  "config/config.yaml",
		Port:    0, // random free port
		Host:    "127.0.0.1",
		DryRun:  &dryRun,
		BaseDir: repoRoot,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	baseURL := "http://127.0.0.1:" + config.ToString(srv.Port)

	// 1. GET /api/state
	resp, err := http.Get(baseURL + "/api/state")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 OK from /api/state, got %d", resp.StatusCode)
	}
	var statePayload map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&statePayload); err != nil {
		t.Fatal(err)
	}
	if statePayload["snapshot"] == nil {
		t.Fatalf("expected snapshot in /api/state response")
	}

	// 2. POST /api/opcua/simulate
	simBody, _ := json.Marshal(map[string]any{
		"nodeId": "ns=2;s=Home.Lights.LivingRoom.State",
		"value":  "1",
	})
	simResp, err := http.Post(baseURL+"/api/opcua/simulate", "application/json", bytes.NewReader(simBody))
	if err != nil {
		t.Fatal(err)
	}
	defer simResp.Body.Close()
	if simResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 OK from /api/opcua/simulate, got %d", simResp.StatusCode)
	}
	var simPayload map[string]any
	if err := json.NewDecoder(simResp.Body).Decode(&simPayload); err != nil {
		t.Fatal(err)
	}
	snap := simPayload["snapshot"].(map[string]any)
	fields := snap["fields"].(map[string]any)
	center := fields["center"].(map[string]any)
	btn0 := center["0"].(map[string]any)
	if btn0["currentState"] != "1" {
		t.Fatalf("expected center button 0 currentState == '1' after /api/opcua/simulate, got %v", btn0["currentState"])
	}
}

// TestLiveOPCUAConnectionAndSessionReuse exercises live OPC UA connection,
// write calls, and session reuse across re-Init when localhost:4840 is reachable.
func TestLiveOPCUAConnectionAndSessionReuse(t *testing.T) {
	conn, err := net.DialTimeout("tcp", "localhost:4840", 200*time.Millisecond)
	if err != nil {
		t.Skip("local OPC-UA server on localhost:4840 not reachable; skipping live test")
	}
	_ = conn.Close()

	opc := interfaces.NewOPCUAIf()
	defer opc.Stop()

	opts := map[string]any{"endpointurl": "opc.tcp://localhost:4840"}
	start := time.Now()
	opc.Init(opts, nil)
	elapsed := time.Since(start)

	snap := opc.GetSubscriptionsSnapshot()
	if !snap.Connected {
		t.Fatalf("expected OPCUAIf to connect to opc.tcp://localhost:4840 during Init (elapsed %v), got connected=%v", elapsed, snap.Connected)
	}

	val, err := opc.Call("ns=2;s=IsBatt1.Kvm.in.Connection", map[string]any{
		"endpointurl": "opc.tcp://localhost:4840",
		"nodeid":      "ns=2;s=IsBatt1.Kvm.out.Connection",
		"id":          "center.0",
		"key":         "0",
		"state":       "0",
		"min":         0,
		"max":         100,
		"color":       "#000000",
		"image":       "",
		"value":       5,
	})
	if err != nil {
		t.Fatalf("expected OPCUAIf.Call write to succeed without 'client not connected', got err: %v", err)
	}
	if val != "waiting" {
		t.Fatalf("expected 'waiting' from OPCUAIf.Call write on connected server, got %v", val)
	}

	// Re-Init with same endpoint (simulating profile switch) and verify session remains connected immediately
	opc.Init(opts, nil)
	if !opc.GetSubscriptionsSnapshot().Connected {
		t.Fatalf("expected OPCUAIf session reuse on profile switch to stay connected")
	}
}

// mockPhysicalDevice is an in-memory thread-safe implementation of
// device.Device used to test hybrid-mode synchronization without real USB/serial
// hardware.
type mockPhysicalDevice struct {
	mu           sync.RWMutex
	connected    bool
	closed       bool
	brightness   float64
	vibrations   []byte
	buttonColors map[string]string
	screenDraws  map[string]int
	screenData   map[string]string
	displays     map[string]device.DisplayInfo
	buttons      []interface{}
	knobs        []string
}

// newMockPhysicalDevice constructs a mockPhysicalDevice configured with
// Loupedeck Live display dimensions, buttons, and knobs.
func newMockPhysicalDevice() *mockPhysicalDevice {
	return &mockPhysicalDevice{
		buttonColors: make(map[string]string),
		screenDraws:  make(map[string]int),
		screenData:   make(map[string]string),
		displays: map[string]device.DisplayInfo{
			"center": {Width: 360, Height: 270},
			"left":   {Width: 60, Height: 270},
			"right":  {Width: 60, Height: 270},
		},
		buttons: []interface{}{0, 1, 2, 3, 4, 5, 6, 7},
		knobs:   []string{"knobTL", "knobCL", "knobBL", "knobTR", "knobCR", "knobBR"},
	}
}

// GetType returns the mock device's human-readable model name.
func (m *mockPhysicalDevice) GetType() string { return "Loupedeck Live" }

// GetModel returns the mock device's short model identifier.
func (m *mockPhysicalDevice) GetModel() string { return "live" }

// GetRows returns the number of rows in the mock center touch grid.
func (m *mockPhysicalDevice) GetRows() int { return 3 }

// GetColumns returns the number of columns in the mock center touch grid.
func (m *mockPhysicalDevice) GetColumns() int { return 4 }

// GetKeySize returns the pixel dimension of each square touch tile.
func (m *mockPhysicalDevice) GetKeySize() int { return 90 }

// GetVisibleX returns the horizontal visible display range in pixels.
func (m *mockPhysicalDevice) GetVisibleX() [2]int { return [2]int{0, 480} }

// GetDisplays returns the mock device's display definitions.
func (m *mockPhysicalDevice) GetDisplays() map[string]device.DisplayInfo { return m.displays }

// GetButtons returns the supported physical button identifiers.
func (m *mockPhysicalDevice) GetButtons() []interface{} { return m.buttons }

// GetKnobs returns the supported rotary knob identifiers.
func (m *mockPhysicalDevice) GetKnobs() []string { return m.knobs }

// Connect marks the mock physical device as connected.
func (m *mockPhysicalDevice) Connect() error {
	m.mu.Lock()
	m.connected = true
	m.mu.Unlock()
	return nil
}

// Close marks the mock physical device as disconnected and closed.
func (m *mockPhysicalDevice) Close() error {
	m.mu.Lock()
	m.connected = false
	m.closed = true
	m.mu.Unlock()
	return nil
}

// SetBrightness records the latest brightness value on the mock device.
func (m *mockPhysicalDevice) SetBrightness(value float64) error {
	m.mu.Lock()
	m.brightness = value
	m.mu.Unlock()
	return nil
}

// Vibrate appends pattern to the recorded vibration history on the mock device.
func (m *mockPhysicalDevice) Vibrate(pattern byte) error {
	m.mu.Lock()
	m.vibrations = append(m.vibrations, pattern)
	m.mu.Unlock()
	return nil
}

// SetButtonColor records the LED color string for physical button id.
func (m *mockPhysicalDevice) SetButtonColor(id interface{}, color string) error {
	m.mu.Lock()
	m.buttonColors[config.ToString(id)] = color
	m.mu.Unlock()
	return nil
}

// DrawScreen invokes drawCallback on an offscreen canvas and stores the
// resulting PNG data URL and draw count for screenName.
func (m *mockPhysicalDevice) DrawScreen(screenName string, drawCallback func(ctx *device.Context2D) error) error {
	dim, ok := m.displays[screenName]
	if !ok {
		return nil
	}
	c := device.NewCanvas(dim.Width, dim.Height)
	ctx := c.GetContext2D()
	ctx.FillStyle = "#000000"
	ctx.FillRect(0, 0, float64(dim.Width), float64(dim.Height))
	if drawCallback != nil {
		if err := drawCallback(ctx); err != nil {
			return err
		}
	}
	dataURL := c.ToDataURL()
	m.mu.Lock()
	m.screenDraws[screenName]++
	m.screenData[screenName] = dataURL
	m.mu.Unlock()
	return nil
}

// GetScreenDataURL returns the last rendered data URL for screenName.
func (m *mockPhysicalDevice) GetScreenDataURL(screenName string) string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.screenData[screenName]
}

// TestHybridModePhysicalAndEmulatedSync verifies that hybrid mode keeps
// emulated and physical devices synchronized across initial rendering,
// brightness, haptics, button-triggered profile switches, and hardware detach.
func TestHybridModePhysicalAndEmulatedSync(t *testing.T) {
	repoRoot := resolveTestRepoRoot(t)
	mockHW := newMockPhysicalDevice()
	dryRun := true

	srv, err := emulator.StartEmulatorServer(emulator.ServerOptions{
		Config:         "config/config.yaml",
		Port:           0,
		Host:           "127.0.0.1",
		DryRun:         &dryRun,
		BaseDir:        repoRoot,
		Hybrid:         true,
		HardwareDevice: mockHW,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	baseURL := "http://127.0.0.1:" + config.ToString(srv.Port)

	// 1. Verify /api/state reports hybrid: true and hardwareConnected: true
	resp, err := http.Get(baseURL + "/api/state")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 OK from /api/state, got %d", resp.StatusCode)
	}
	var statePayload map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&statePayload); err != nil {
		t.Fatal(err)
	}
	if statePayload["hybrid"] != true {
		t.Fatalf("expected /api/state hybrid == true, got %v", statePayload["hybrid"])
	}
	snap, ok := statePayload["snapshot"].(map[string]any)
	if !ok {
		t.Fatalf("expected snapshot object in /api/state")
	}
	if snap["hybrid"] != true {
		t.Fatalf("expected snapshot.hybrid == true, got %v", snap["hybrid"])
	}
	devSnap, ok := snap["device"].(map[string]any)
	if !ok {
		t.Fatalf("expected snapshot.device object in /api/state")
	}
	if devSnap["hybrid"] != true {
		t.Fatalf("expected snapshot.device.hybrid == true, got %v", devSnap["hybrid"])
	}
	if devSnap["hardwareConnected"] != true {
		t.Fatalf("expected snapshot.device.hardwareConnected == true, got %v", devSnap["hardwareConnected"])
	}

	// 2. Verify initial screen draws & button LED colors synced to both emulated and physical devices
	mockHW.mu.RLock()
	hwConnected := mockHW.connected
	hwBtn1 := mockHW.buttonColors["1"]
	hwBtn2 := mockHW.buttonColors["2"]
	hwCenterDraws := mockHW.screenDraws["center"]
	hwCenterURL := mockHW.screenData["center"]
	mockHW.mu.RUnlock()

	if !hwConnected {
		t.Fatalf("expected mock hardware device to be connected")
	}
	if hwCenterDraws == 0 || hwCenterURL == "" {
		t.Fatalf("expected center screen to be drawn on mock hardware device")
	}
	if hwCenterURL != srv.EmulatedDevice.GetScreenDataURL("center") {
		t.Fatalf("expected center screen data URL to match between emulated and hardware devices")
	}

	emuSnap := srv.EmulatedDevice.GetSnapshot()
	emuBtnColors := emuSnap["buttonColors"].(map[string]string)
	if hwBtn1 != "rgba(0, 255, 0)" || emuBtnColors["1"] != "rgba(0, 255, 0)" {
		t.Fatalf("expected button 1 LED rgba(0, 255, 0) on both devices, got hw=%q emu=%q", hwBtn1, emuBtnColors["1"])
	}
	if hwBtn2 != "rgba(0, 0, 85)" || emuBtnColors["2"] != "rgba(0, 0, 85)" {
		t.Fatalf("expected button 2 LED rgba(0, 0, 85) on both devices, got hw=%q emu=%q", hwBtn2, emuBtnColors["2"])
	}

	// 3. Verify brightness & vibration sync to both devices
	if err := srv.Handler.ChangeBrightness(0.55); err != nil {
		t.Fatal(err)
	}
	if err := srv.Handler.Vibrate(device.HAPTIC["SHORT"]); err != nil {
		t.Fatal(err)
	}
	mockHW.mu.RLock()
	hwBrightness := mockHW.brightness
	hwVibCount := len(mockHW.vibrations)
	hwLastVib := byte(0)
	if hwVibCount > 0 {
		hwLastVib = mockHW.vibrations[hwVibCount-1]
	}
	mockHW.mu.RUnlock()

	srv.EmulatedDevice.Mu.RLock()
	emuBrightness := srv.EmulatedDevice.Brightness
	emuLastVib := srv.EmulatedDevice.LastVibration
	srv.EmulatedDevice.Mu.RUnlock()

	if hwBrightness != 0.55 || emuBrightness != 0.55 {
		t.Fatalf("expected brightness 0.55 on both devices, got hw=%v emu=%v", hwBrightness, emuBrightness)
	}
	if hwVibCount == 0 || hwLastVib != device.HAPTIC["SHORT"] || emuLastVib == nil || emuLastVib.Pattern != device.HAPTIC["SHORT"] {
		t.Fatalf("expected vibration SHORT synced to both devices, got hw=%v emu=%+v", hwLastVib, emuLastVib)
	}

	// 4. Verify button input triggers profile switch and syncs LEDs and screens on both devices
	beforeCenterURL := srv.EmulatedDevice.GetScreenDataURL("center")
	srv.EmulatedDevice.TriggerButtonDown(2)
	srv.EmulatedDevice.TriggerButtonUp(2)
	srv.Handler.UpdateScreens(false)

	if srv.Handler.CurrentProfile != 1 {
		t.Fatalf("expected CurrentProfile == 1 after button 2 press, got %d", srv.Handler.CurrentProfile)
	}

	mockHW.mu.RLock()
	hwBtn2After := mockHW.buttonColors["2"]
	hwCenterAfter := mockHW.screenData["center"]
	mockHW.mu.RUnlock()
	emuBtnColorsAfter := srv.EmulatedDevice.GetSnapshot()["buttonColors"].(map[string]string)

	if hwBtn2After != "rgba(0, 255, 0)" || emuBtnColorsAfter["2"] != "rgba(0, 255, 0)" {
		t.Fatalf("expected button 2 LED rgba(0, 255, 0) on both devices after profile switch, got hw=%q emu=%q", hwBtn2After, emuBtnColorsAfter["2"])
	}
	if hwCenterAfter == beforeCenterURL || hwCenterAfter != srv.EmulatedDevice.GetScreenDataURL("center") {
		t.Fatalf("expected center screen to update and match on both devices after profile switch")
	}

	// 5. Verify waiting-for-hardware GetType() when hardware disconnects in hybrid mode
	srv.Handler.HybridDevice.SetHardwareDevice(nil)
	if gotType := srv.Handler.HybridDevice.GetType(); gotType != "Loupedeck Live (Hybrid - Waiting for Hardware)" {
		t.Fatalf("unexpected GetType() without hardware: %q", gotType)
	}
}

// TestKnobRotateTransmitsDataAndClampsRange verifies that rotary knob events
// emit shell and OPC UA activities even when profile-level click filters
// ("pressed" or "released") are configured, and that values clamp to [min, max].
func TestKnobRotateTransmitsDataAndClampsRange(t *testing.T) {
	repoRoot := resolveTestRepoRoot(t)
	cfgPath := filepath.Join(repoRoot, "config/config.yaml")

	var actMu sync.Mutex
	var activities []interfaces.ActivityEntry
	emitter := func(entry interfaces.ActivityEntry) {
		actMu.Lock()
		activities = append(activities, entry)
		actMu.Unlock()
	}

	takeActivities := func() []interfaces.ActivityEntry {
		actMu.Lock()
		defer actMu.Unlock()
		out := make([]interfaces.ActivityEntry, len(activities))
		copy(out, activities)
		activities = nil
		return out
	}

	assertRotatedActivities := func(entries []interfaces.ActivityEntry, expectedVal string) {
		t.Helper()
		var hasShell, hasOPCUA bool
		for _, e := range entries {
			if e.Event != "rotated" {
				continue
			}
			if !strings.Contains(e.Formatted, expectedVal) {
				continue
			}
			switch e.Interface {
			case "shell":
				hasShell = true
			case "opcua":
				hasOPCUA = true
			}
		}
		if !hasShell || !hasOPCUA {
			t.Fatalf("expected both shell and opcua rotated activities containing %q, got %+v", expectedVal, entries)
		}
	}

	getKnobValue := func(h *commander.BaseLoupeDeckHandler, id string) float64 {
		t.Helper()
		snap := h.GetSnapshot()
		fields := snap["fields"].(map[string]any)
		knobs := fields["knobs"].(map[string]any)
		knob := knobs[id].(map[string]any)
		val, ok := config.ToFloat(knob["value"])
		if !ok {
			t.Fatalf("expected numeric value for %s, got %v", id, knob["value"])
		}
		return val
	}

	emu := device.NewEmulatedLoupedeckDevice(device.EmulatedDeviceOptions{Model: "live"})
	handler, err := commander.NewBaseLoupeDeckHandler(cfgPath, commander.HandlerOptions{
		Device:          emu,
		Emulate:         true,
		DryRun:          true,
		ExitOnStop:      false,
		BaseDir:         repoRoot,
		ActivityEmitter: emitter,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer handler.Stop()

	if err := handler.Start(); err != nil {
		t.Fatal(err)
	}

	if handler.CurrentProfile != 0 {
		t.Fatalf("expected initial profile 0, got %d", handler.CurrentProfile)
	}

	// Profile 0 (lights, parameters.filter: pressed): rotate +1 -> 51
	takeActivities()
	emu.TriggerRotate("knobTL", 1)
	if val := getKnobValue(handler, "knobTL"); val != 51 {
		t.Fatalf("expected knobTL value == 51 after +1 rotation, got %v", val)
	}
	assertRotatedActivities(takeActivities(), "51")

	// Rotate clockwise beyond 100 -> clamped to 100 (no wrap to 0)
	emu.TriggerRotate("knobTL", 60)
	takeActivities()
	emu.TriggerRotate("knobTL", 1)
	if val := getKnobValue(handler, "knobTL"); val != 100 {
		t.Fatalf("expected knobTL value clamped to 100, got %v", val)
	}
	assertRotatedActivities(takeActivities(), "100")

	// Rotate counter-clockwise below 0 -> clamped to 0 (no wrap to 100)
	emu.TriggerRotate("knobTL", -150)
	takeActivities()
	emu.TriggerRotate("knobTL", -1)
	if val := getKnobValue(handler, "knobTL"); val != 0 {
		t.Fatalf("expected knobTL value clamped to 0, got %v", val)
	}
	assertRotatedActivities(takeActivities(), "0")

	// Verify clicking knobTL still emits Event == "pressed" activity
	takeActivities()
	emu.TriggerButtonDown("knobTL")
	emu.TriggerButtonUp("knobTL")
	clickEntries := takeActivities()
	hasPressed := false
	for _, e := range clickEntries {
		if e.Event == "pressed" {
			hasPressed = true
			break
		}
	}
	if !hasPressed {
		t.Fatalf("expected clicking knobTL to emit Event == \"pressed\" activity, got %+v", clickEntries)
	}

	// Switch to profile 1 (sockets, parameters.filter: released)
	emu.TriggerButtonDown(2)
	emu.TriggerButtonUp(2)
	handler.UpdateScreens(false)
	if handler.CurrentProfile != 1 {
		t.Fatalf("expected CurrentProfile == 1 after pressing button 2, got %d", handler.CurrentProfile)
	}

	// Rotate knobTL +1 -> 51 despite profile filter: released
	takeActivities()
	emu.TriggerRotate("knobTL", 1)
	if val := getKnobValue(handler, "knobTL"); val != 51 {
		t.Fatalf("expected knobTL value == 51 on profile 1, got %v", val)
	}
	assertRotatedActivities(takeActivities(), "51")
}

// TestButtonLevelBarRenderingOrderAndDirections verifies that the optional fill-level
// bar is off by default, renders between background color and icon graphic when
// enabled, supports dynamic {value} text formatting, clamps values in [min, max],
// and fills from bottom, top, left, and right directions.
func TestButtonLevelBarRenderingOrderAndDirections(t *testing.T) {
	assertPixelRGBA := func(t *testing.T, img *image.RGBA, x, y int, want color.RGBA, label string) {
		t.Helper()
		got := img.RGBAAt(x, y)
		if got != want {
			t.Fatalf("%s at (%d,%d): got %+v, want %+v", label, x, y, got, want)
		}
	}

	bgCol := color.RGBA{R: 0x1e, G: 0x29, B: 0x3b, A: 255}
	barCol := color.RGBA{R: 0x22, G: 0xc5, B: 0x5e, A: 255}
	redCol := color.RGBA{R: 255, G: 0, B: 0, A: 255}

	// 1. Default (levelBar: false): bottom pixel is background color #1e293b, not #22c55e
	defaultData := map[string]any{
		"params": map[string]any{
			"color":      "#1e293b",
			"levelColor": "#22c55e",
			"min":        0.0,
			"max":        100.0,
			"value":      50.0,
		},
		"states": map[string]any{
			"default": map[string]any{},
		},
	}
	defaultBtn := commander.NewButton("left-default", 60, 270, defaultData, "0", nil, 0, 0, nil)
	defaultCanvas := device.NewCanvas(60, 270)
	defaultBtn.Draw(0, 0, defaultCanvas.GetContext2D())
	assertPixelRGBA(t, defaultCanvas.Img, 30, 220, bgCol, "levelBar=false bottom pixel")

	// 2. Enabled (levelBar: true, value: 50, min: 0, max: 100, 60x270 canvas)
	data := map[string]any{
		"params": map[string]any{
			"color":          "#1e293b",
			"textColor":      "#ffffff",
			"textAlign":      "center",
			"textBaseline":   "top",
			"levelBar":       true,
			"levelColor":     "#22c55e",
			"levelDirection": "bottom",
			"min":            0.0,
			"max":            100.0,
			"value":          50.0,
		},
		"states": map[string]any{
			"default": map[string]any{},
		},
	}
	btn := commander.NewButton("left-0", 60, 270, data, "0", nil, 0, 0, nil)

	canvasNoImg := device.NewCanvas(60, 270)
	btn.Draw(0, 0, canvasNoImg.GetContext2D())
	assertPixelRGBA(t, canvasNoImg.Img, 30, 10, bgCol, "top pixel without graphic")
	assertPixelRGBA(t, canvasNoImg.Img, 30, 220, barCol, "bottom pixel without graphic")

	// Attach in-memory RGBA icon with opaque red pixel at (30, 220) and transparent elsewhere
	icon := image.NewRGBA(image.Rect(0, 0, 60, 270))
	icon.SetRGBA(30, 220, redCol)
	btn.ImgBuffers["default"] = icon

	canvasWithImg := device.NewCanvas(60, 270)
	btn.Draw(0, 0, canvasWithImg.GetContext2D())
	assertPixelRGBA(t, canvasWithImg.Img, 30, 220, redCol, "graphic pixel drawn on top of level bar")
	assertPixelRGBA(t, canvasWithImg.Img, 10, 220, barCol, "level bar shows through transparent graphic")
	assertPixelRGBA(t, canvasWithImg.Img, 10, 10, bgCol, "background shows above fill level")

	// Dynamic text "VOL {value}%" and SetValue(80)
	btn.Mu.Lock()
	btn.Params["text"] = "VOL {value}%"
	btn.ImgBuffers["default"] = nil
	btn.Mu.Unlock()

	if gotText := btn.GetSnapshot()["text"]; gotText != "VOL 50%" {
		t.Fatalf("expected snapshot text \"VOL 50%%\", got %v", gotText)
	}

	btn.SetValue(80)
	if gotText := btn.GetSnapshot()["text"]; gotText != "VOL 80%" {
		t.Fatalf("expected snapshot text \"VOL 80%%\" after SetValue(80), got %v", gotText)
	}
	canvas80 := device.NewCanvas(60, 270)
	btn.Draw(0, 0, canvas80.GetContext2D())
	assertPixelRGBA(t, canvas80.Img, 10, 80, barCol, "80% fill at (10,80)")

	// 3. Check levelDirection: top, left, right at 50%
	btn.SetValue(50)
	btn.Mu.Lock()
	btn.Params["text"] = ""
	btn.Params["levelDirection"] = "top"
	btn.Mu.Unlock()
	canvasTop := device.NewCanvas(60, 270)
	btn.Draw(0, 0, canvasTop.GetContext2D())
	assertPixelRGBA(t, canvasTop.Img, 30, 40, barCol, "top direction filled")
	assertPixelRGBA(t, canvasTop.Img, 30, 220, bgCol, "top direction unfilled")

	btn.Mu.Lock()
	btn.Params["levelDirection"] = "left"
	btn.Mu.Unlock()
	canvasLeft := device.NewCanvas(60, 270)
	btn.Draw(0, 0, canvasLeft.GetContext2D())
	assertPixelRGBA(t, canvasLeft.Img, 10, 135, barCol, "left direction filled")
	assertPixelRGBA(t, canvasLeft.Img, 50, 135, bgCol, "left direction unfilled")

	btn.Mu.Lock()
	btn.Params["levelDirection"] = "right"
	btn.Mu.Unlock()
	canvasRight := device.NewCanvas(60, 270)
	btn.Draw(0, 0, canvasRight.GetContext2D())
	assertPixelRGBA(t, canvasRight.Img, 50, 135, barCol, "right direction filled")
	assertPixelRGBA(t, canvasRight.Img, 10, 135, bgCol, "right direction unfilled")

	// 4. SetValue(0) draws no level bar; SetValue(150) clamps to 100%
	btn.Mu.Lock()
	btn.Params["levelDirection"] = "bottom"
	btn.Mu.Unlock()
	btn.SetValue(0)
	canvasZero := device.NewCanvas(60, 270)
	btn.Draw(0, 0, canvasZero.GetContext2D())
	assertPixelRGBA(t, canvasZero.Img, 30, 260, bgCol, "SetValue(0) draws no level bar")
	assertPixelRGBA(t, canvasZero.Img, 30, 10, bgCol, "SetValue(0) top pixel background")

	btn.SetValue(150)
	if got := btn.GetValue(); got != 100 {
		t.Fatalf("expected SetValue(150) to clamp to 100, got %v", got)
	}
	canvasFull := device.NewCanvas(60, 270)
	btn.Draw(0, 0, canvasFull.GetContext2D())
	assertPixelRGBA(t, canvasFull.Img, 30, 5, barCol, "SetValue(150) clamps to 100% top pixel")
	assertPixelRGBA(t, canvasFull.Img, 30, 260, barCol, "SetValue(150) clamps to 100% bottom pixel")
}

// TestLevelBarDynamicUpdateViaOPCUAAndKnobGroup verifies config validation for
// levelBar fields, knob-to-display group synchronization on rotation, and
// live OPC UA value updates on both the touch display and knob.
func TestLevelBarDynamicUpdateViaOPCUAAndKnobGroup(t *testing.T) {
	tmpDir := t.TempDir()
	profilePath := filepath.Join(tmpDir, "profile-pa.yaml")
	cfgPath := filepath.Join(tmpDir, "config.yaml")

	profileYAML := `profile: "PA Control"
parameters:
  hostname: "127.0.0.1"
  endpointurl: "opc.tcp://{hostname}:4840"
  namespace: 2
default:
  color: "#1e293b"
  textColor: "#ffffff"
touch:
  center:
    "0":
      params:
        text: "MASTER"
      states:
        default: {}
  left:
    "0":
      params:
        color: "#1e293b"
        textColor: "#ffffff"
        text: "VOL {value}%"
        levelBar: true
        levelColor: "#22c55e"
        levelDirection: "bottom"
        min: 0
        max: 100
        value: 25
        group: "pa-volume"
        nodeid: "ns=2;s=PA.Master.VolumeOut"
      states:
        default: {}
  right:
    "0":
      params:
        text: "RIGHT"
      states:
        default: {}
knobs:
  knobTL:
    params:
      group: "pa-volume"
      min: 0
      max: 100
      value: 25
      nodeid: "ns=2;s=PA.Master.VolumeOut"
    states:
      "0":
        opcua: "ns=2;s=PA.Master.VolumeIn"
buttons:
  "0":
    params:
      text: "HOME"
    states:
      "0": {}
`
	cfgYAML := `application: PA Controller
device: Loupedeck Live
profiles:
  - name: pa
    file: profile-pa.yaml
`
	if err := os.WriteFile(profilePath, []byte(profileYAML), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfgPath, []byte(cfgYAML), 0o600); err != nil {
		t.Fatal(err)
	}

	report := config.ValidateAppConfigFile("config.yaml", tmpDir)
	if !report.Valid {
		t.Fatalf("expected config to be valid, got errors: %+v", report.Errors)
	}
	if report.Summary.ErrorCount != 0 {
		t.Fatalf("expected 0 errors, got %d: %+v", report.Summary.ErrorCount, report.Errors)
	}
	for _, w := range report.Warnings {
		if strings.Contains(w.Path, "levelBar") || strings.Contains(w.Path, "levelColor") || strings.Contains(w.Path, "levelDirection") {
			t.Fatalf("unexpected validation warning for levelBar config: %+v", w)
		}
	}
	if report.Summary.WarningCount != 0 {
		t.Fatalf("expected 0 warnings, got %d: %+v", report.Summary.WarningCount, report.Warnings)
	}

	emu := device.NewEmulatedLoupedeckDevice(device.EmulatedDeviceOptions{Model: "live"})
	handler, err := commander.NewBaseLoupeDeckHandler(cfgPath, commander.HandlerOptions{
		Device:     emu,
		Emulate:    true,
		DryRun:     true,
		ExitOnStop: false,
		BaseDir:    tmpDir,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer handler.Stop()

	if err := handler.Start(); err != nil {
		t.Fatal(err)
	}

	var clockMu sync.Mutex
	curNow := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	fakeNow := func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return curNow
	}
	handler.Mu.RLock()
	leftBtn := handler.Screens["left"].GetButton("0")
	knobBtn := handler.Knobs.GetButton("knobTL")
	handler.Mu.RUnlock()
	if leftBtn == nil || knobBtn == nil {
		t.Fatalf("expected left.0 and knobTL buttons to be registered")
	}
	leftBtn.SetNowFn(fakeNow)
	knobBtn.SetNowFn(fakeNow)

	getControlSnap := func(fieldName, controlID string) map[string]any {
		t.Helper()
		snap := handler.GetSnapshot()
		fields := snap["fields"].(map[string]any)
		fieldMap := fields[fieldName].(map[string]any)
		return fieldMap[controlID].(map[string]any)
	}

	// Rotate knobTL by +15 -> touch.left."0" value == 40, text == "VOL 40%", left screen changes
	beforeLeftURL := emu.GetScreenDataURL("left")
	emu.TriggerRotate("knobTL", 15)
	handler.UpdateScreens(false)
	afterRotateLeftURL := emu.GetScreenDataURL("left")
	if beforeLeftURL == afterRotateLeftURL {
		t.Fatalf("expected left screen dataURL to change after knobTL rotation")
	}

	leftSnap := getControlSnap("left", "0")
	if gotVal, ok := config.ToFloat(leftSnap["value"]); !ok || gotVal != 40 {
		t.Fatalf("expected touch.left.0 value == 40 after knobTL +15 rotation, got %v", leftSnap["value"])
	}
	if leftSnap["text"] != "VOL 40%" {
		t.Fatalf("expected touch.left.0 text == \"VOL 40%%\", got %v", leftSnap["text"])
	}

	// Advance past the 600ms rotary echo-suppression window, then simulate OPC UA
	// update -> 85 on both touch.left."0" and knobTL, left screen changes
	clockMu.Lock()
	curNow = curNow.Add(commander.DefaultRotateEchoSuppressDuration + 50*time.Millisecond)
	clockMu.Unlock()
	pushed := handler.Ifaces.OPCUA.SimulateNodeValue("ns=2;s=PA.Master.VolumeOut", 85)
	if len(pushed) == 0 {
		t.Fatalf("expected SimulateNodeValue to update subscribed controls")
	}
	handler.UpdateScreens(false)
	afterOPCUALeftURL := emu.GetScreenDataURL("left")
	if afterRotateLeftURL == afterOPCUALeftURL {
		t.Fatalf("expected left screen dataURL to change after OPC UA update")
	}

	leftSnapAfter := getControlSnap("left", "0")
	if gotVal, ok := config.ToFloat(leftSnapAfter["value"]); !ok || gotVal != 85 {
		t.Fatalf("expected touch.left.0 value == 85 after OPC UA update, got %v", leftSnapAfter["value"])
	}
	if leftSnapAfter["text"] != "VOL 85%" {
		t.Fatalf("expected touch.left.0 text == \"VOL 85%%\", got %v", leftSnapAfter["text"])
	}

	knobSnapAfter := getControlSnap("knobs", "knobTL")
	if gotVal, ok := config.ToFloat(knobSnapAfter["value"]); !ok || gotVal != 85 {
		t.Fatalf("expected knobTL value == 85 after OPC UA update, got %v", knobSnapAfter["value"])
	}
}

// TestButtonLevelBarRenderingAndLayerOrder verifies that the optional fill-level
// bar renders between the background color and the icon graphic, supports all
// four directions, responds to numeric nodeid updates, and formats levelText.
func TestButtonLevelBarRenderingAndLayerOrder(t *testing.T) {
	assertPixelRGBA := func(t *testing.T, img *image.RGBA, x, y int, want color.RGBA, label string) {
		t.Helper()
		got := img.RGBAAt(x, y)
		if got != want {
			t.Fatalf("%s at (%d,%d): got %+v, want %+v", label, x, y, got, want)
		}
	}

	bgCol := color.RGBA{R: 0x1e, G: 0x29, B: 0x3b, A: 255}
	barCol := color.RGBA{R: 0x22, G: 0xc5, B: 0x5e, A: 255}
	redCol := color.RGBA{R: 255, G: 0, B: 0, A: 255}

	// Build a 60x270 transparent icon with a small centered opaque red square [24,36) x [130,142)
	icon := image.NewRGBA(image.Rect(0, 0, 60, 270))
	for yy := 130; yy < 142; yy++ {
		for xx := 24; xx < 36; xx++ {
			icon.SetRGBA(xx, yy, redCol)
		}
	}

	data := map[string]any{
		"params": map[string]any{
			"color":          "#1e293b",
			"textColor":      "#ffffff",
			"text":           "PA VOL",
			"textAlign":      "center",
			"textBaseline":   "top",
			"levelBar":       true,
			"levelColor":     "#22c55e",
			"levelDirection": "bottom",
			"levelText":      "{value}%",
			"min":            0.0,
			"max":            100.0,
			"value":          50.0,
			"nodeid":         "ns=2;s=PA.Master.VolumeOut",
		},
		"states": map[string]any{
			"default": map[string]any{},
		},
	}

	btn := commander.NewButton("left-0", 60, 270, data, "0", nil, 0, 0, nil)
	btn.ImgBuffers["default"] = icon

	// 1. Bottom fill at 50% (y in [135, 270))
	canvas := device.NewCanvas(60, 270)
	btn.Draw(0, 0, canvas.GetContext2D())

	assertPixelRGBA(t, canvas.Img, 5, 35, bgCol, "top area background")
	assertPixelRGBA(t, canvas.Img, 5, 200, barCol, "bottom area fill bar")
	assertPixelRGBA(t, canvas.Img, 30, 136, redCol, "centered icon over fill bar")

	snap := btn.GetSnapshot()
	if snap["levelBar"] != true {
		t.Fatalf("expected snapshot levelBar=true, got %v", snap["levelBar"])
	}
	if snap["levelText"] != "50%" {
		t.Fatalf("expected snapshot levelText=\"50%%\", got %v", snap["levelText"])
	}

	// 2. When levelBar is disabled, bottom area remains background color
	btn.Mu.Lock()
	btn.Params["levelBar"] = false
	btn.Mu.Unlock()
	canvasDisabled := device.NewCanvas(60, 270)
	btn.Draw(0, 0, canvasDisabled.GetContext2D())
	assertPixelRGBA(t, canvasDisabled.Img, 5, 200, bgCol, "bottom area when levelBar=false")

	// Re-enable levelBar and test ButtonStateChanged numeric update -> 80% (y in [54, 270))
	btn.Mu.Lock()
	btn.Params["levelBar"] = true
	btn.Mu.Unlock()
	btn.ButtonStateChanged(0, "nodeid", "ns=2;s=PA.Master.VolumeOut", 80)

	btn.Mu.RLock()
	val := config.ToFloatDefault(btn.Params["value"], -1)
	btn.Mu.RUnlock()
	if val != 80 {
		t.Fatalf("expected value == 80 after ButtonStateChanged, got %v", val)
	}

	canvas80 := device.NewCanvas(60, 270)
	btn.Draw(0, 0, canvas80.GetContext2D())
	assertPixelRGBA(t, canvas80.Img, 5, 70, barCol, "80% fill bar at y=70")
	assertPixelRGBA(t, canvas80.Img, 5, 30, bgCol, "unfilled background at y=30")

	snap80 := btn.GetSnapshot()
	if snap80["levelText"] != "80%" {
		t.Fatalf("expected snapshot levelText=\"80%%\", got %v", snap80["levelText"])
	}

	// 3. Check levelDirection: top, left, right at 50%
	btn.Mu.Lock()
	btn.Params["value"] = 50.0
	btn.Params["levelDirection"] = "top"
	btn.Mu.Unlock()
	canvasTop := device.NewCanvas(60, 270)
	btn.Draw(0, 0, canvasTop.GetContext2D())
	assertPixelRGBA(t, canvasTop.Img, 5, 40, barCol, "top direction filled")
	assertPixelRGBA(t, canvasTop.Img, 5, 200, bgCol, "top direction unfilled")

	btn.Mu.Lock()
	btn.Params["levelDirection"] = "left"
	btn.Mu.Unlock()
	canvasLeft := device.NewCanvas(60, 270)
	btn.Draw(0, 0, canvasLeft.GetContext2D())
	assertPixelRGBA(t, canvasLeft.Img, 10, 200, barCol, "left direction filled")
	assertPixelRGBA(t, canvasLeft.Img, 50, 200, bgCol, "left direction unfilled")

	btn.Mu.Lock()
	btn.Params["levelDirection"] = "right"
	btn.Mu.Unlock()
	canvasRight := device.NewCanvas(60, 270)
	btn.Draw(0, 0, canvasRight.GetContext2D())
	assertPixelRGBA(t, canvasRight.Img, 50, 200, barCol, "right direction filled")
	assertPixelRGBA(t, canvasRight.Img, 10, 200, bgCol, "right direction unfilled")
}

// TestButtonDrawRotatedAndFormattedSideDisplay verifies that Button.Draw
// renders fontSize, fontWeight, and textRotation (-90) centered on a 60x270
// side display, and resets formatting before rendering horizontal levelText.
func TestButtonDrawRotatedAndFormattedSideDisplay(t *testing.T) {
	bgCol := color.RGBA{R: 0x0f, G: 0x17, B: 0x2a, A: 255}
	data := map[string]any{
		"params": map[string]any{
			"color":        "#0f172a",
			"textColor":    "#f8fafc",
			"text":         "POWER",
			"fontSize":     32.0,
			"fontWeight":   "bold",
			"textRotation": -90,
			"textAlign":    "center",
			"textBaseline": "middle",
		},
		"states": map[string]any{
			"default": map[string]any{},
		},
	}

	btn := commander.NewButton("right-0", 60, 270, data, "0", nil, 0, 0, nil)
	canvas := device.NewCanvas(60, 270)
	btn.Draw(0, 0, canvas.GetContext2D())

	b := canvas.Img.Bounds()
	minX, minY := b.Max.X, b.Max.Y
	maxX, maxY := -1, -1
	count := 0
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			if canvas.Img.RGBAAt(x, y) != bgCol {
				count++
				if x < minX {
					minX = x
				}
				if x > maxX {
					maxX = x
				}
				if y < minY {
					minY = y
				}
				if y > maxY {
					maxY = y
				}
			}
		}
	}
	if count == 0 {
		t.Fatalf("expected non-background pixels for rotated side-display button text")
	}
	w := maxX - minX + 1
	h := maxY - minY + 1
	if h <= w {
		t.Fatalf("expected rotated \"POWER\" bounding box height > width, got w=%d h=%d", w, h)
	}
	centerX := float64(minX+maxX) / 2.0
	centerY := float64(minY+maxY) / 2.0
	if centerX < 20 || centerX > 40 {
		t.Fatalf("expected centered X near 30, got %.1f", centerX)
	}
	if centerY < 115 || centerY > 155 {
		t.Fatalf("expected centered Y near 135, got %.1f", centerY)
	}
}

// TestButtonDrawOutlineOffsetsAndBorder verifies Button.Draw support for
// textOutlineColor/textOutlineWidth, textOffsetX/textOffsetY, and
// borderColor/borderWidth, while keeping levelText un-outlined.
func TestButtonDrawOutlineOffsetsAndBorder(t *testing.T) {
	bgCol := color.RGBA{R: 0x11, G: 0x22, B: 0x33, A: 255}
	outlineCol := color.RGBA{R: 0x00, G: 0x00, B: 0x00, A: 255}
	fillCol := color.RGBA{R: 0xff, G: 0xff, B: 0xff, A: 255}
	borderCol := color.RGBA{R: 0xff, G: 0xaa, B: 0x00, A: 255}

	// Render baseline button without offsets to compare bounding box shift
	baseData := map[string]any{
		"params": map[string]any{
			"color":        "#112233",
			"textColor":    "#ffffff",
			"text":         "OK",
			"fontSize":     20.0,
			"fontWeight":   "bold",
			"textAlign":    "center",
			"textBaseline": "middle",
		},
		"states": map[string]any{"default": map[string]any{}},
	}
	baseBtn := commander.NewButton("c-0", 90, 90, baseData, "0", nil, 0, 0, nil)
	baseCanvas := device.NewCanvas(90, 90)
	baseBtn.Draw(0, 0, baseCanvas.GetContext2D())

	// Render button with outline, offsets, and border
	styledData := map[string]any{
		"params": map[string]any{
			"color":            "#112233",
			"textColor":        "#ffffff",
			"text":             "OK",
			"fontSize":         20.0,
			"fontWeight":       "bold",
			"textAlign":        "center",
			"textBaseline":     "middle",
			"textOutlineColor": "#000000",
			"textOutlineWidth": 2,
			"textOffsetX":      10.0,
			"textOffsetY":      -12.0,
			"borderColor":      "#ffaa00",
			"borderWidth":      2,
			"levelBar":         true,
			"levelColor":       "#112233",
			"levelText":        "50%",
		},
		"states": map[string]any{"default": map[string]any{}},
	}
	styledBtn := commander.NewButton("c-1", 90, 90, styledData, "0", nil, 0, 0, nil)
	styledCanvas := device.NewCanvas(90, 90)
	styledBtn.Draw(0, 0, styledCanvas.GetContext2D())

	// Check border pixels on outer 2px ring and interior not overwritten by border
	for _, pt := range [][2]int{{0, 0}, {1, 1}, {88, 88}, {89, 89}, {45, 0}, {0, 45}} {
		if got := styledCanvas.Img.RGBAAt(pt[0], pt[1]); got != borderCol {
			t.Fatalf("expected border pixel %v == %+v, got %+v", pt, borderCol, got)
		}
	}
	if got := styledCanvas.Img.RGBAAt(2, 2); got != bgCol {
		t.Fatalf("expected pixel (2,2) inside border to be bg %+v, got %+v", bgCol, got)
	}

	// Check text outline pixels are present in upper half (around y=33) and shifted right+up
	avgCenter := func(img *image.RGBA, yMin, yMax int, target color.RGBA) (float64, float64, int) {
		sumX, sumY, cnt := 0, 0, 0
		for y := yMin; y < yMax; y++ {
			for x := 3; x < 87; x++ {
				if img.RGBAAt(x, y) == target {
					sumX += x
					sumY += y
					cnt++
				}
			}
		}
		if cnt == 0 {
			return 0, 0, 0
		}
		return float64(sumX) / float64(cnt), float64(sumY) / float64(cnt), cnt
	}

	bx, by, bCnt := avgCenter(baseCanvas.Img, 3, 87, fillCol)
	sx, sy, sCnt := avgCenter(styledCanvas.Img, 3, 60, fillCol)
	_, _, outlineCnt := avgCenter(styledCanvas.Img, 3, 60, outlineCol)
	if bCnt == 0 || sCnt == 0 || outlineCnt == 0 {
		t.Fatalf("expected non-zero fill/outline pixels: base=%d styled=%d outline=%d", bCnt, sCnt, outlineCnt)
	}
	if sx <= bx+5 || sy >= by-5 {
		t.Fatalf("expected textOffsetX=10,textOffsetY=-12 to shift center right and up: base=(%.1f,%.1f) styled=(%.1f,%.1f)", bx, by, sx, sy)
	}

	// Ensure levelText at bottom (y in [65, 87)) has white text without black outline
	_, _, levelOutlineCnt := avgCenter(styledCanvas.Img, 65, 87, outlineCol)
	if levelOutlineCnt != 0 {
		t.Fatalf("expected levelText to reset TextOutlineColor/Width, found %d outline pixels", levelOutlineCnt)
	}
}

// TestButtonRotatedSuppressesStaleNodeIDEcho verifies that stale nodeid echoes
// arriving within the rotary echo-suppression window do not revert active knob
// turns, while updates after the window or after a matching echo are accepted.
func TestButtonRotatedSuppressesStaleNodeIDEcho(t *testing.T) {
	data := map[string]any{
		"params": map[string]any{
			"value":  50.0,
			"nodeid": "ns=2;s=Is1.Audio.out.VolumeRadio",
		},
		"states": map[string]any{
			"0": map[string]any{},
		},
	}

	btn := commander.NewButton("knobTL", 90, 90, data, "knobTL", nil, 0, 0, nil)

	var clockMu sync.Mutex
	curNow := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	btn.SetNowFn(func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return curNow
	})
	setNow := func(ts time.Time) {
		clockMu.Lock()
		curNow = ts
		clockMu.Unlock()
	}

	t0 := curNow
	for i := 0; i < 3; i++ {
		if !btn.Rotated(1) {
			t.Fatalf("expected Rotated(1) #%d to succeed", i+1)
		}
	}
	if got := btn.GetValue(); got != 53 {
		t.Fatalf("expected value == 53 after three +1 rotations, got %v", got)
	}

	// Within 600ms suppression window (+200ms): stale echo 51 is suppressed.
	setNow(t0.Add(200 * time.Millisecond))
	btn.ButtonStateChanged(0, "nodeid", "ns=2;s=Is1.Audio.out.VolumeRadio", 51)
	if got := btn.GetValue(); got != 53 {
		t.Fatalf("expected stale echo 51 to be suppressed (value == 53), got %v", got)
	}

	// Past suppression window (+650ms): external update 70 is accepted.
	t1 := t0.Add(650 * time.Millisecond)
	setNow(t1)
	btn.ButtonStateChanged(0, "nodeid", "ns=2;s=Is1.Audio.out.VolumeRadio", 70)
	if got := btn.GetValue(); got != 70 {
		t.Fatalf("expected external update 70 after suppression window, got %v", got)
	}

	// Rotate +1 (70 -> 71), matching echo at +100ms clears window, then 80 at +150ms is accepted.
	if !btn.Rotated(1) {
		t.Fatalf("expected Rotated(1) to succeed")
	}
	if got := btn.GetValue(); got != 71 {
		t.Fatalf("expected value == 71 after +1 rotation, got %v", got)
	}
	setNow(t1.Add(100 * time.Millisecond))
	btn.ButtonStateChanged(0, "nodeid", "ns=2;s=Is1.Audio.out.VolumeRadio", 71)
	setNow(t1.Add(150 * time.Millisecond))
	btn.ButtonStateChanged(0, "nodeid", "ns=2;s=Is1.Audio.out.VolumeRadio", 80)
	if got := btn.GetValue(); got != 80 {
		t.Fatalf("expected external update 80 after matching echo cleared window, got %v", got)
	}
}

// TestButtonIndependentBorderNodeID verifies that borderNodeid updates change
// rendered border pixels and snapshot values without altering button Index/state.
func TestButtonIndependentBorderNodeID(t *testing.T) {
	data := map[string]any{
		"params": map[string]any{
			"color":        "#112233",
			"borderWidth":  2,
			"borderNodeid": "ns=2;s=Port.{key}.Link",
			"borderColors": map[string]string{
				"true":    "#22c55e",
				"false":   "#ef4444",
				"default": "#555555",
			},
		},
		"states": map[string]any{
			"off": map[string]any{},
			"on":  map[string]any{},
		},
	}

	btn := commander.NewButton("c-1", 90, 90, data, "1", nil, 0, 0, nil)
	if got := config.ToString(btn.Params["borderNodeid"]); got != "ns=2;s=Port.1.Link" {
		t.Fatalf("expected expanded borderNodeid ns=2;s=Port.1.Link, got %q", got)
	}

	drawAndPixel := func(px, py int) color.RGBA {
		c := device.NewCanvas(90, 90)
		btn.Draw(0, 0, c.GetContext2D())
		return c.Img.RGBAAt(px, py)
	}

	// Default color before any borderNodeid update.
	if got, want := drawAndPixel(0, 0), (color.RGBA{R: 0x55, G: 0x55, B: 0x55, A: 255}); got != want {
		t.Fatalf("expected default border pixel %+v, got %+v", want, got)
	}

	// Independent borderNodeid update true -> green border, state remains "off" (index 0).
	btn.ButtonStateChanged(0, "borderNodeid", "ns=2;s=Port.1.Link", true)
	if btn.Index != 0 {
		t.Fatalf("expected Index to remain 0 after borderNodeid update, got %d", btn.Index)
	}
	snap := btn.GetSnapshot()
	if snap["currentState"] != "off" || snap["borderColor"] != "#22c55e" || snap["borderValue"] != "true" {
		t.Fatalf("unexpected snapshot after borderNodeid=true: %+v", snap)
	}
	if got, want := drawAndPixel(0, 0), (color.RGBA{R: 0x22, G: 0xc5, B: 0x5e, A: 255}); got != want {
		t.Fatalf("expected green border pixel %+v, got %+v", want, got)
	}
	// Interior pixel remains background color.
	if got, want := drawAndPixel(2, 2), (color.RGBA{R: 0x11, G: 0x22, B: 0x33, A: 255}); got != want {
		t.Fatalf("expected interior pixel %+v, got %+v", want, got)
	}

	// Bool-ish "0" matches "false" -> red border, state still unchanged.
	btn.ButtonStateChanged(0, "borderNodeid", "ns=2;s=Port.1.Link", 0)
	if btn.Index != 0 {
		t.Fatalf("expected Index to remain 0 after borderNodeid=0, got %d", btn.Index)
	}
	if got, want := drawAndPixel(89, 89), (color.RGBA{R: 0xef, G: 0x44, B: 0x44, A: 255}); got != want {
		t.Fatalf("expected red border pixel %+v, got %+v", want, got)
	}

	// Mismatched nodeid is ignored.
	btn.ButtonStateChanged(0, "borderNodeid", "ns=2;s=Port.99.Link", true)
	if got, want := drawAndPixel(0, 0), (color.RGBA{R: 0xef, G: 0x44, B: 0x44, A: 255}); got != want {
		t.Fatalf("expected mismatched borderNodeid update to be ignored, got %+v", got)
	}
}

// TestButtonIndependentIndicatorNodeID verifies that indicatorNodeid updates
// render the corner LED dot and contrast ring without changing button Index/state.
func TestButtonIndependentIndicatorNodeID(t *testing.T) {
	data := map[string]any{
		"params": map[string]any{
			"color":             "#112233",
			"borderWidth":       2,
			"indicatorNodeid":   "ns=2;s=Port.{key}.Poe",
			"indicatorPosition": "top-right",
			"indicatorRadius":   7,
			"indicatorColors": map[string]any{
				"true":  "#ffaa00",
				"false": "#444444",
			},
		},
		"states": map[string]any{
			"idle":   map[string]any{},
			"active": map[string]any{},
		},
	}

	btn := commander.NewButton("c-1", 90, 90, data, "1", nil, 0, 0, nil)
	if got := config.ToString(btn.Params["indicatorNodeid"]); got != "ns=2;s=Port.1.Poe" {
		t.Fatalf("expected expanded indicatorNodeid ns=2;s=Port.1.Poe, got %q", got)
	}

	bgCol := color.RGBA{R: 0x11, G: 0x22, B: 0x33, A: 255}
	ringCol := color.RGBA{R: 0x11, G: 0x11, B: 0x11, A: 255}
	onCol := color.RGBA{R: 0xff, G: 0xaa, B: 0x00, A: 255}
	offCol := color.RGBA{R: 0x44, G: 0x44, B: 0x44, A: 255}

	// Center for top-right on 90x90 with r=7, margin=6 -> (77, 13).
	c0 := device.NewCanvas(90, 90)
	btn.Draw(0, 0, c0.GetContext2D())
	if got := c0.Img.RGBAAt(77, 13); got != bgCol {
		t.Fatalf("expected no indicator before value update, got %+v", got)
	}

	btn.ButtonStateChanged(0, "indicatorNodeid", "ns=2;s=Port.1.Poe", true)
	if btn.Index != 0 {
		t.Fatalf("expected Index to remain 0 after indicatorNodeid=true, got %d", btn.Index)
	}
	snap := btn.GetSnapshot()
	if snap["currentState"] != "active" || snap["indicatorColor"] != "#ffaa00" || snap["indicatorValue"] != "true" {
		t.Fatalf("unexpected snapshot after indicatorNodeid=true: %+v", snap)
	}

	c1 := device.NewCanvas(90, 90)
	btn.Draw(0, 0, c1.GetContext2D())
	if got := c1.Img.RGBAAt(77, 13); got != onCol {
		t.Fatalf("expected indicator center (77,13) == %+v, got %+v", onCol, got)
	}
	if got := c1.Img.RGBAAt(69, 13); got != ringCol {
		t.Fatalf("expected indicator contrast ring (69,13) == %+v, got %+v", ringCol, got)
	}

	btn.ButtonStateChanged(0, "indicatorNodeid", "ns=2;s=Port.1.Poe", false)
	if btn.Index != 0 {
		t.Fatalf("expected Index to remain 0 after indicatorNodeid=false, got %d", btn.Index)
	}
	c2 := device.NewCanvas(90, 90)
	btn.Draw(0, 0, c2.GetContext2D())
	if got := c2.Img.RGBAAt(77, 13); got != offCol {
		t.Fatalf("expected indicator center (77,13) == %+v after false, got %+v", offCol, got)
	}
}

// TestOPCUASubscriptionsBorderAndIndicator verifies that collectProfileSubscriptions
// registers borderNodeid and indicatorNodeid params and routes simulated updates.
func TestOPCUASubscriptionsBorderAndIndicator(t *testing.T) {
	opc := interfaces.NewOPCUAIf()
	opc.SetDryRun(true)

	prof := &config.Profile{
		Parameters: map[string]any{
			"endpointurl": "opc.tcp://127.0.0.1:4840",
		},
		Touch: config.TouchConfig{
			Center: map[string]any{
				"0": map[string]any{
					"params": map[string]any{
						"nodeid":          "ns=2;s=KVM.{key}.State",
						"borderNodeid":    "ns=2;s=KVM.{key}.Border",
						"indicatorNodeid": "ns=2;s=KVM.{key}.Indicator",
					},
					"states": map[string]any{
						"0": map[string]any{},
					},
				},
			},
		},
	}

	opc.Init(prof.Parameters, prof)
	snap := opc.GetSubscriptionsSnapshot()

	found := map[string]string{}
	for _, n := range snap.Nodes {
		for _, m := range n.Mappings {
			found[n.NodeID] = m.Attribute
		}
	}
	if found["ns=2;s=KVM.0.Border"] != "borderNodeid" {
		t.Fatalf("expected ns=2;s=KVM.0.Border mapped to borderNodeid, got %+v", found)
	}
	if found["ns=2;s=KVM.0.Indicator"] != "indicatorNodeid" {
		t.Fatalf("expected ns=2;s=KVM.0.Indicator mapped to indicatorNodeid, got %+v", found)
	}
	if found["ns=2;s=KVM.0.State"] != "nodeid" {
		t.Fatalf("expected ns=2;s=KVM.0.State mapped to nodeid, got %+v", found)
	}

	pushedBorder := opc.SimulateNodeValue("ns=2;s=KVM.0.Border", true)
	if len(pushedBorder) != 1 || pushedBorder[0] != "center.0:borderNodeid" {
		t.Fatalf("unexpected SimulateNodeValue targets for borderNodeid: %+v", pushedBorder)
	}
	pushedInd := opc.SimulateNodeValue("ns=2;s=KVM.0.Indicator", false)
	if len(pushedInd) != 1 || pushedInd[0] != "center.0:indicatorNodeid" {
		t.Fatalf("unexpected SimulateNodeValue targets for indicatorNodeid: %+v", pushedInd)
	}
}
