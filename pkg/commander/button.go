package commander

import (
	"fmt"
	"image"
	"math"
	"strconv"
	"strings"
	"sync"
	"time"

	"gitlab.com/keckxde/loupedeck-commander-go/pkg/config"
	"gitlab.com/keckxde/loupedeck-commander-go/pkg/device"
	"gitlab.com/keckxde/loupedeck-commander-go/pkg/interfaces"
)

// Button behavior types and minimum-press timing mode constants.
const (
	// ButtonTypeNone represents an unspecified button behavior type.
	ButtonTypeNone = ""
	// ButtonTypeToggle advances and persists state on each press/release cycle.
	ButtonTypeToggle = "TOGGLE"
	// ButtonTypePush activates state while held and reverts on release.
	ButtonTypePush = "PUSH"

	// MinPressedImmediate runs the command on press even when minPressed is configured.
	MinPressedImmediate = "immediate"
	// MinPressedDelayed defers command execution until release after holding for minPressed ms.
	MinPressedDelayed = "delayed"

	// DefaultRotateEchoSuppressDuration is the default window after a local
	// rotary or group-synced value change during which stale mismatched nodeid
	// echoes are suppressed.
	DefaultRotateEchoSuppressDuration = 600 * time.Millisecond
)

// Button manages the state machine, rendering, image caching, hold timing,
// and command execution for an individual hardware, rotary, or touchscreen control.
type Button struct {
	Mu                   sync.RWMutex
	ID                   string
	Profile              *config.Profile
	Params               map[string]interface{}
	States               map[string]map[string]interface{}
	Keys                 []string
	ImgBuffers           map[string]image.Image
	Index                int
	IndexBeforePress     int
	HoldTimer            *time.Timer
	EnforcedIndex          int
	EnforcedBlink          bool
	EnforcedBorderValue    string
	HasBorderValue         bool
	EnforcedIndicatorValue string
	HasIndicatorValue      bool
	Inversed               bool
	Event                string
	PressActive          bool
	TimeStampPressed     int64
	TimeStampRelease     int64
	TimeHold             int64
	Counter              int
	Ifaces               *interfaces.Manager
	lastLocalValueUpdate time.Time
	rotateEchoSuppress   time.Duration
	nowFn                func() time.Time
}

// NewButton constructs a Button with default rendering and interaction parameters,
// merged with profile-level parameters, per-button params, states, and legacy properties.
func NewButton(id string, width, height float64, data map[string]interface{}, key string, profile *config.Profile, offsetX, offsetY float64, ifaces *interfaces.Manager) *Button {
	b := &Button{
		ID:            id,
		Profile:       profile,
		States:        make(map[string]map[string]interface{}),
		Keys:          []string{},
		ImgBuffers:    make(map[string]image.Image),
		Index:         0,
		EnforcedIndex: -1,
		EnforcedBlink: false,
		Inversed:      false,
		Ifaces:        ifaces,
		Params: map[string]interface{}{
			"key":            key,
			"state":          "",
			"width":          width,
			"height":         height,
			"offsetX":        offsetX,
			"offsetY":        offsetY,
			"min":            0.0,
			"max":            100.0,
			"x":              0.0,
			"y":              0.0,
			"color":          "#000000",
			"text":           "",
			"textColor":      "#ffffff",
			"textAlign":      "center",
			"textBaseline":   "top",
			"font":           "16px Arial",
			"value":          50.0,
			"touchvalue":     50.0,
			"minPressed":     0.0,
			"minPressedMode": MinPressedImmediate,
			"moveLeft":       false,
			"moveRight":      false,
			"moveUp":         false,
			"moveDown":       false,
			"nodeid":         "",
			"type":           ButtonTypeToggle,
			"group":          key,
			"filter":         "",
			"blink":          false,
			"vibrate":        false,
			"profile":        "",
			"brightness":     nil,
			"default":        "0",
			"image":          "",
			"levelBar":       false,
			"levelColor":     "#22c55e",
			"levelDirection": "bottom",
			"levelText":      "",
		},
	}

	if profile != nil && profile.Parameters != nil {
		for _, k := range config.OrderedKeys(profile.Parameters) {
			b.Params[k] = profile.Parameters[k]
		}
	}
	b.Params["key"] = key

	if data != nil {
		if rawParams, ok := data["params"].(map[string]interface{}); ok && rawParams != nil {
			for _, k := range config.OrderedKeys(rawParams) {
				b.Params[k] = rawParams[k]
			}
			merged := b.getParamsLocked(nil)
			b.Params["group"] = config.FormatTemplate(config.ToString(b.Params["group"]), merged)
			b.Params["nodeid"] = config.FormatTemplate(config.ToString(b.Params["nodeid"]), merged)
			if bn := config.ToString(b.Params["borderNodeid"]); bn != "" {
				b.Params["borderNodeid"] = config.FormatTemplate(bn, merged)
			}
			if in := config.ToString(b.Params["indicatorNodeid"]); in != "" {
				b.Params["indicatorNodeid"] = config.FormatTemplate(in, merged)
			}
		}

		if rawStates, ok := data["states"].(map[string]interface{}); ok && rawStates != nil {
			keys := config.OrderedKeys(rawStates)
			b.Keys = keys
			for _, k := range keys {
				if sm, ok := rawStates[k].(map[string]interface{}); ok && sm != nil {
					b.States[k] = config.CloneMap(sm)
				} else {
					b.States[k] = make(map[string]interface{})
				}
			}
			defStr := config.ToString(b.Params["default"])
			defIdx := indexOf(b.Keys, defStr)
			if defIdx >= 0 {
				b.Index = defIdx
			} else if len(b.Keys) > 0 {
				b.Params["default"] = b.Keys[0]
			}
			if len(b.Keys) > 0 && b.Index >= 0 && b.Index < len(b.Keys) {
				b.Params["state"] = b.Keys[b.Index]
			}
		}

		// Legacy properties
		if v, ok := data["minPressed"]; ok && v != nil {
			b.Params["minPressed"] = v
		}
		if v, ok := data["text"]; ok && v != nil {
			b.Params["text"] = v
		}
		if v, ok := data["nodeid"]; ok && v != nil {
			b.Params["nodeid"] = config.FormatTemplate(config.ToString(v), b.getParamsLocked(nil))
		}
		if v, ok := data["type"]; ok && v != nil {
			b.Params["type"] = v
		}
		if v, ok := data["default"]; ok && v != nil {
			if idx := indexOf(b.Keys, config.ToString(v)); idx >= 0 {
				b.Index = idx
			}
		}
		if v, ok := data["group"]; ok && v != nil {
			b.Params["group"] = config.FormatTemplate(config.ToString(v), b.getParamsLocked(nil))
		}
	}

	merged := b.getParamsLocked(nil)
	if bn := config.ToString(b.Params["borderNodeid"]); bn != "" {
		b.Params["borderNodeid"] = config.FormatTemplate(bn, merged)
	}
	if in := config.ToString(b.Params["indicatorNodeid"]); in != "" {
		b.Params["indicatorNodeid"] = config.FormatTemplate(in, merged)
	}

	return b
}

// indexOf returns the first index of item in slice, or -1 if not found.
func indexOf(slice []string, item string) int {
	for i, s := range slice {
		if s == item {
			return i
		}
	}
	return -1
}

// SetState sets the button's active state by state key name, "on"/"off" alias,
// or numeric index (wrapping modulo len(Keys)).
func (b *Button) SetState(val interface{}) {
	b.Mu.Lock()
	defer b.Mu.Unlock()

	switch v := val.(type) {
	case string:
		idx := indexOf(b.Keys, v)
		if idx >= 0 {
			b.Index = idx
		} else if v == "on" && len(b.Keys) > 1 {
			b.Index = 1
		} else if v == "off" {
			b.Index = 0
		} else if n, err := strconv.Atoi(v); err == nil {
			b.Index = n
		}
	case int:
		b.Index = v
	case float64:
		b.Index = int(v)
	}

	if len(b.Keys) > 0 {
		if b.Index < 0 || b.Index >= len(b.Keys) {
			b.Index = ((b.Index % len(b.Keys)) + len(b.Keys)) % len(b.Keys)
		}
		b.Params["state"] = b.Keys[b.Index]
	}
}

// parseTargetProfileInt parses a non-negative integer profile index from val.
func parseTargetProfileInt(val interface{}) (int, bool) {
	if val == nil {
		return 0, false
	}
	s := strings.TrimSpace(config.ToString(val))
	if s == "" {
		return 0, false
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil || f != math.Trunc(f) || f < 0 {
		return 0, false
	}
	return int(f), true
}

// GetTargetProfile returns the configured target profile index from the
// button's params or state definitions, if any.
func (b *Button) GetTargetProfile() (int, bool) {
	b.Mu.RLock()
	defer b.Mu.RUnlock()

	if p, ok := parseTargetProfileInt(b.Params["profile"]); ok {
		return p, true
	}
	for _, k := range b.Keys {
		if elem := b.States[k]; elem != nil {
			if p, ok := parseTargetProfileInt(elem["profile"]); ok {
				return p, true
			}
		}
	}
	return 0, false
}

// getCurrentElementLocked returns the state map for the button's current Index.
// Caller must hold b.Mu.
func (b *Button) getCurrentElementLocked() map[string]interface{} {
	if b.Index < 0 || b.Index >= len(b.Keys) {
		return nil
	}
	state := b.Keys[b.Index]
	return b.States[state]
}

// getParamsLocked merges profile parameters, button parameters, optional state
// element overrides, and runtime event metadata into a single map.
// Caller must hold b.Mu.
func (b *Button) getParamsLocked(elem map[string]interface{}) map[string]interface{} {
	out := make(map[string]interface{})
	if b.Profile != nil && b.Profile.Parameters != nil {
		for k, v := range b.Profile.Parameters {
			out[k] = v
		}
	}
	for k, v := range b.Params {
		out[k] = v
	}
	for k, v := range elem {
		out[k] = v
	}
	stateStr := config.ToString(b.Params["state"])
	if len(b.Keys) > 0 && b.Index >= 0 && b.Index < len(b.Keys) {
		stateStr = b.Keys[b.Index]
	}
	out["id"] = b.ID
	out["state"] = stateStr
	out["event"] = b.Event
	out["pressed"] = b.Event == "pressed"
	out["released"] = b.Event == "released"
	out["rotated"] = b.Event == "rotated"
	return out
}

// GetSnapshot returns a thread-safe serializable snapshot of the button's
// current state, visual attributes, and runtime flags for the Web Emulator UI.
func (b *Button) GetSnapshot() map[string]interface{} {
	b.Mu.RLock()
	defer b.Mu.RUnlock()

	currentStateName := ""
	if b.Index >= 0 && b.Index < len(b.Keys) {
		currentStateName = b.Keys[b.Index]
	}
	currentElem := b.getCurrentElementLocked()
	merged := b.getParamsLocked(currentElem)

	rawText := config.ToString(merged["text"])
	formattedText := ""
	if rawText != "" {
		formattedText = config.FormatTemplate(rawText, merged)
	}
	rawLevelText := config.ToString(merged["levelText"])
	formattedLevelText := ""
	if rawLevelText != "" {
		formattedLevelText = config.FormatTemplate(rawLevelText, merged)
	}
	isBlink := isTruthyBlink(merged["blink"]) || b.EnforcedBlink
	borderColor := resolveColorFromMap(merged["borderColors"], b.EnforcedBorderValue, b.HasBorderValue)
	if borderColor == "" {
		borderColor = strings.TrimSpace(config.ToString(merged["borderColor"]))
	}
	indicatorColor := resolveColorFromMap(merged["indicatorColors"], b.EnforcedIndicatorValue, b.HasIndicatorValue)
	availCopy := make([]string, len(b.Keys))
	copy(availCopy, b.Keys)

	return map[string]interface{}{
		"id":              b.ID,
		"key":             b.Params["key"],
		"currentIndex":    b.Index,
		"currentState":    currentStateName,
		"availableStates": availCopy,
		"pressActive":     b.PressActive,
		"inversed":        b.Inversed,
		"enforcedIndex":   b.EnforcedIndex,
		"enforcedBlink":   b.EnforcedBlink,
		"group":           b.Params["group"],
		"value":           b.Params["value"],
		"nodeid":          b.Params["nodeid"],
		"color":           merged["color"],
		"textColor":       merged["textColor"],
		"borderColor":     borderColor,
		"indicatorColor":  indicatorColor,
		"borderValue":     b.EnforcedBorderValue,
		"indicatorValue":  b.EnforcedIndicatorValue,
		"text":            formattedText,
		"rawText":         rawText,
		"image":           config.ToString(merged["image"]),
		"levelBar":        isTruthyBlink(merged["levelBar"]),
		"levelColor":      config.ToString(merged["levelColor"]),
		"levelDirection":  config.ToString(merged["levelDirection"]),
		"levelText":       formattedLevelText,
		"blink":           isBlink,
		"type":            b.Params["type"],
		"minPressed":      b.Params["minPressed"],
		"minPressedMode":  b.Params["minPressedMode"],
	}
}

// resolveColorFromMap looks up a hex color string in rawMap (supporting
// map[string]string and map[string]interface{}) for val when hasVal is true,
// checking exact match, lowercase match, and bool-ish equivalents ("true"<->"1",
// "false"<->"0"), and falling back to the "default" key if present.
func resolveColorFromMap(rawMap interface{}, val string, hasVal bool) string {
	if rawMap == nil {
		return ""
	}
	lookup := func(key string) (string, bool) {
		switch m := rawMap.(type) {
		case map[string]string:
			v, ok := m[key]
			return strings.TrimSpace(v), ok
		case map[string]interface{}:
			v, ok := m[key]
			if !ok || v == nil {
				return "", false
			}
			return strings.TrimSpace(config.ToString(v)), true
		default:
			return "", false
		}
	}

	if hasVal {
		if c, ok := lookup(val); ok {
			return c
		}
		lower := strings.ToLower(strings.TrimSpace(val))
		if lower != val {
			if c, ok := lookup(lower); ok {
				return c
			}
		}
		switch lower {
		case "true":
			if c, ok := lookup("1"); ok {
				return c
			}
		case "1":
			if c, ok := lookup("true"); ok {
				return c
			}
		case "false":
			if c, ok := lookup("0"); ok {
				return c
			}
		case "0":
			if c, ok := lookup("false"); ok {
				return c
			}
		}
	}
	if c, ok := lookup("default"); ok {
		return c
	}
	return ""
}

// isTruthyBlink interprets boolean, numeric, and string blink values.
func isTruthyBlink(val interface{}) bool {
	if val == nil {
		return false
	}
	switch v := val.(type) {
	case bool:
		return v
	case int:
		return v != 0
	case int64:
		return v != 0
	case float64:
		return v != 0
	case string:
		lower := strings.ToLower(strings.TrimSpace(v))
		return lower == "true" || lower == "1" || lower == "on"
	default:
		return false
	}
}

// IsBlinking reports whether blinking is currently active via state params or
// EnforcedBlink.
func (b *Button) IsBlinking() bool {
	b.Mu.RLock()
	defer b.Mu.RUnlock()
	elem := b.getCurrentElementLocked()
	params := b.getParamsLocked(elem)
	if isTruthyBlink(params["blink"]) {
		return true
	}
	return b.EnforcedBlink
}

// GetGroup returns the button's configured group identifier.
func (b *Button) GetGroup() string {
	b.Mu.RLock()
	defer b.Mu.RUnlock()
	return config.ToString(b.Params["group"])
}

// GetValue returns the button's current numeric value in a thread-safe manner.
func (b *Button) GetValue() float64 {
	b.Mu.RLock()
	defer b.Mu.RUnlock()
	return config.ToFloatDefault(b.Params["value"], 50)
}

// now returns the current timestamp using nowFn when configured or time.Now
// otherwise. Caller must hold b.Mu.
func (b *Button) now() time.Time {
	if b.nowFn != nil {
		return b.nowFn()
	}
	return time.Now()
}

// echoSuppressDuration returns the configured echo-suppression window,
// defaulting to DefaultRotateEchoSuppressDuration when unset. Caller must hold b.Mu.
func (b *Button) echoSuppressDuration() time.Duration {
	if b.rotateEchoSuppress > 0 {
		return b.rotateEchoSuppress
	}
	return DefaultRotateEchoSuppressDuration
}

// SetValue clamps val to [min, max] and updates the button's numeric value in
// a thread-safe manner.
func (b *Button) SetValue(val float64) {
	b.Mu.Lock()
	defer b.Mu.Unlock()
	minVal := config.ToFloatDefault(b.Params["min"], 0)
	maxVal := config.ToFloatDefault(b.Params["max"], 100)
	if val < minVal {
		val = minVal
	} else if val > maxVal {
		val = maxVal
	}
	b.Params["value"] = val
	b.lastLocalValueUpdate = b.now()
}

// DrawPhysical sends the current state's RGB LED color for hardware button id
// to dev.
func (b *Button) DrawPhysical(dev device.Device, id string) error {
	b.Mu.RLock()
	elem := b.getCurrentElementLocked()
	if elem == nil {
		b.Mu.RUnlock()
		return nil
	}
	params := b.getParamsLocked(elem)
	colorStr := config.ToString(elem["color"])
	if colorStr == "" {
		colorStr = config.ToString(params["color"])
	}
	b.Mu.RUnlock()

	if colorStr == "" || len(colorStr) < 7 {
		return nil
	}
	r, err1 := strconv.ParseInt(colorStr[1:3], 16, 32)
	g, err2 := strconv.ParseInt(colorStr[3:5], 16, 32)
	bl, err3 := strconv.ParseInt(colorStr[5:7], 16, 32)
	if err1 != nil || err2 != nil || err3 != nil {
		return nil
	}

	var targetID interface{} = id
	if idx, err := strconv.Atoi(id); err == nil {
		targetID = idx
	}
	rgbaStr := fmt.Sprintf("rgba(%d, %d, %d)", r, g, bl)
	return dev.SetButtonColor(targetID, rgbaStr)
}

// Draw renders the button's background, blink inversion, cached image, and
// templated label onto ctx at the given grid row and column.
func (b *Button) Draw(row, column int, ctx *device.Context2D) {
	b.Mu.Lock()
	elem := b.getCurrentElementLocked()
	params := b.getParamsLocked(elem)
	stateKey := ""
	if b.Index >= 0 && b.Index < len(b.Keys) {
		stateKey = b.Keys[b.Index]
	}
	imgBuf := b.ImgBuffers[stateKey]

	x := config.ToFloatDefault(params["offsetX"], 0)
	y := config.ToFloatDefault(params["offsetY"], 0)
	w := config.ToFloatDefault(params["width"], 90)
	h := config.ToFloatDefault(params["height"], 90)

	if w > h {
		x += float64(2+column) * (w - h) / 2.0
		w = h
	}

	b.Counter++
	if ctx == nil {
		b.Mu.Unlock()
		return
	}

	x += float64(column) * w
	y += float64(row) * h

	if isTruthyBlink(params["blink"]) || b.EnforcedBlink {
		b.Inversed = !b.Inversed
	}

	colorStr := config.ToString(params["color"])
	textColorStr := config.ToString(params["textColor"])
	if b.Inversed {
		colorStr = config.ToString(params["textColor"])
		textColorStr = config.ToString(params["color"])
	}
	if b.PressActive {
		colorStr = config.DarkerColor(colorStr, 0.5)
	}

	levelBarEnabled := isTruthyBlink(params["levelBar"])
	levelColorStr := config.ToString(params["levelColor"])
	if levelColorStr == "" {
		levelColorStr = "#22c55e"
	}
	if b.PressActive {
		levelColorStr = config.DarkerColor(levelColorStr, 0.5)
	}
	levelDir := strings.ToLower(strings.TrimSpace(config.ToString(params["levelDirection"])))
	curVal := config.ToFloatDefault(params["value"], 0)
	minVal := config.ToFloatDefault(params["min"], 0)
	maxVal := config.ToFloatDefault(params["max"], 100)
	borderColor := resolveColorFromMap(params["borderColors"], b.EnforcedBorderValue, b.HasBorderValue)
	if borderColor == "" {
		borderColor = strings.TrimSpace(config.ToString(params["borderColor"]))
	}
	bw := config.ToIntDefault(params["borderWidth"], 2)
	indicatorColor := resolveColorFromMap(params["indicatorColors"], b.EnforcedIndicatorValue, b.HasIndicatorValue)
	indicatorPosition := strings.ToLower(strings.TrimSpace(config.ToString(params["indicatorPosition"])))
	indicatorRadius := config.ToIntDefault(params["indicatorRadius"], 7)
	b.Mu.Unlock()

	ctx.FillStyle = colorStr
	ctx.FillRect(x, y, w, h)

	if levelBarEnabled && maxVal > minVal {
		ratio := (curVal - minVal) / (maxVal - minVal)
		if ratio < 0 {
			ratio = 0
		} else if ratio > 1 {
			ratio = 1
		}
		if ratio > 0 {
			ctx.FillStyle = levelColorStr
			switch levelDir {
			case "top":
				fh := math.Round(h * ratio)
				ctx.FillRect(x, y, w, fh)
			case "left":
				fw := math.Round(w * ratio)
				ctx.FillRect(x, y, fw, h)
			case "right":
				fw := math.Round(w * ratio)
				ctx.FillRect(x+w-fw, y, fw, h)
			default: // "bottom"
				fh := math.Round(h * ratio)
				ctx.FillRect(x, y+h-fh, w, fh)
			}
		}
	}

	if imgBuf != nil {
		ctx.DrawImage(imgBuf, x, y, w, h)
	}

	rawText := config.ToString(params["text"])
	if rawText != "" {
		ctx.FillStyle = textColorStr
		ctx.Font = config.ToString(params["font"])
		ctx.FontSize = config.ToFloatDefault(params["fontSize"], 0)
		ctx.FontWeight = config.ToString(params["fontWeight"])
		ctx.TextRotation = config.ToIntDefault(params["textRotation"], 0)
		outlineColor := strings.TrimSpace(config.ToString(params["textOutlineColor"]))
		if outlineColor != "" && config.IsValidHexColor(outlineColor) {
			ctx.TextOutlineColor = outlineColor
			ctx.TextOutlineWidth = config.ToIntDefault(params["textOutlineWidth"], 0)
		} else {
			ctx.TextOutlineColor = ""
			ctx.TextOutlineWidth = 0
		}
		textAlign := config.ToString(params["textAlign"])
		textBaseline := config.ToString(params["textBaseline"])
		ctx.TextAlign = textAlign
		ctx.TextBaseline = textBaseline

		dynamicText := config.FormatTemplate(rawText, params)
		tx := x
		ty := y
		switch textAlign {
		case "center":
			tx += w / 2.0
		case "left":
			tx += 12.0
		case "right":
			tx += w - 12.0
		}
		switch textBaseline {
		case "middle":
			ty += h / 2.0
		case "top":
			ty += 6.0
			ctx.TextBaseline = "top"
		case "bottom":
			ty += h - 12.0
			ctx.TextBaseline = "bottom"
		}
		tx += config.ToFloatDefault(params["textOffsetX"], 0)
		ty += config.ToFloatDefault(params["textOffsetY"], 0)
		ctx.FillText(dynamicText, tx, ty)
	}

	if levelBarEnabled {
		if rawLevelText := config.ToString(params["levelText"]); rawLevelText != "" {
			dynamicLevelText := config.FormatTemplate(rawLevelText, params)
			ctx.FillStyle = textColorStr
			ctx.Font = config.ToString(params["font"])
			ctx.FontSize = 0
			ctx.FontWeight = ""
			ctx.TextRotation = 0
			ctx.TextOutlineColor = ""
			ctx.TextOutlineWidth = 0
			ctx.TextAlign = "center"
			ty := y + h - 10.0
			ctx.TextBaseline = "bottom"
			if rawText != "" && strings.ToLower(config.ToString(params["textBaseline"])) == "bottom" {
				ty = y + 6.0
				ctx.TextBaseline = "top"
			}
			ctx.FillText(dynamicLevelText, x+w/2.0, ty)
		}
	}

	if borderColor != "" && config.IsValidHexColor(borderColor) && bw > 0 {
		ctx.FillStyle = borderColor
		ctx.StrokeRect(x, y, w, h, bw)
	}

	if indicatorColor != "" && config.IsValidHexColor(indicatorColor) && indicatorRadius > 0 {
		r := float64(indicatorRadius)
		margin := float64(bw) + 4.0
		if margin < 6.0 {
			margin = 6.0
		}
		cx := x + w - r - margin
		cy := y + r + margin
		switch indicatorPosition {
		case "top-left":
			cx = x + r + margin
			cy = y + r + margin
		case "bottom-left":
			cx = x + r + margin
			cy = y + h - r - margin
		case "bottom-right":
			cx = x + w - r - margin
			cy = y + h - r - margin
		}
		ctx.FillStyle = "#111111"
		ctx.FillCircle(cx, cy, r+2)
		ctx.FillStyle = indicatorColor
		ctx.FillCircle(cx, cy, r)
	}
}

// Load preloads and caches all state icon images configured for the button,
// returning true if every configured image loaded successfully.
func (b *Button) Load(globalConfig *config.Profile) bool {
	b.Mu.Lock()
	defer b.Mu.Unlock()
	b.Profile = globalConfig
	allLoaded := true
	for _, key := range b.Keys {
		elem := b.States[key]
		if elem == nil {
			continue
		}
		file := config.ToString(elem["image"])
		if file == "" {
			file = config.ToString(b.Params["image"])
		}
		if file != "" {
			resolvedFile := file
			if globalConfig != nil && globalConfig.BaseDir != "" && !strings.HasPrefix(file, "/") {
				resolvedFile = globalConfig.BaseDir + "/" + file
			}
			img, err := device.LoadCachedImage(resolvedFile)
			if err != nil {
				img, err = device.LoadCachedImage(file)
			}
			if err != nil {
				allLoaded = false
			} else {
				b.ImgBuffers[key] = img
			}
		}
	}
	return allLoaded
}

// Pressed handles a button press event, arming any hold timer, advancing state
// index, and executing immediate press commands when configured.
func (b *Button) Pressed() bool {
	b.Mu.Lock()
	if b.HoldTimer != nil {
		b.HoldTimer.Stop()
		b.HoldTimer = nil
	}

	b.PressActive = true
	b.TimeStampPressed = time.Now().UnixMilli()
	b.IndexBeforePress = b.Index

	currentElem := b.getCurrentElementLocked()
	currentParams := b.getParamsLocked(currentElem)
	minPressed := config.ToIntDefault(currentParams["minPressed"], 0)
	mode := config.ToString(currentParams["minPressedMode"])
	if mode == "" {
		mode = MinPressedImmediate
	}

	var vibratePattern interface{} = byte(0x01)
	if v, exists := currentParams["vibrate"]; exists && v != nil && v != "" && v != false {
		vibratePattern = v
	}

	if minPressed > 0 {
		b.HoldTimer = time.AfterFunc(time.Duration(minPressed)*time.Millisecond, func() {
			b.Mu.Lock()
			b.HoldTimer = nil
			stillActive := b.PressActive
			if stillActive {
				b.TimeHold = time.Now().UnixMilli() - b.TimeStampPressed
			}
			ifaces := b.Ifaces
			b.Mu.Unlock()
			if stillActive && ifaces != nil {
				ifaces.EmitProfileEvent(interfaces.ProfileEvent{
					Type:  "vibrate",
					Value: vibratePattern,
				})
			}
		})
	}

	executeOnPress := (mode == MinPressedImmediate) || (minPressed <= 0)
	idxForExec := b.Index
	b.Index = idxForExec
	b.Event = "pressed"
	b.Index++

	if b.EnforcedIndex >= 0 && b.Index != b.EnforcedIndex {
		b.Index = b.EnforcedIndex
	}
	if len(b.Keys) > 0 {
		if b.Index < 0 {
			b.Index = len(b.Keys) - 1
		}
		b.Index %= len(b.Keys)
		b.Params["state"] = b.Keys[b.Index]
	}
	b.Mu.Unlock()

	if executeOnPress {
		// Temporarily run command using idxForExec just like updateState(this.#index, "pressed", executeOnPress) before this.#index++
		b.runCommandAtIndex(idxForExec, "pressed")
	}
	return true
}

// Released handles a button release event, cancelling any hold timer, enforcing
// minPressed delayed checks, updating push/toggle state, and running release actions.
func (b *Button) Released() bool {
	b.Mu.Lock()
	if b.HoldTimer != nil {
		b.HoldTimer.Stop()
		b.HoldTimer = nil
	}
	if !b.PressActive {
		b.Mu.Unlock()
		return false
	}

	b.PressActive = false
	b.Inversed = false
	elem := b.getCurrentElementLocked()
	if elem == nil {
		b.Mu.Unlock()
		return false
	}
	b.TimeStampRelease = time.Now().UnixMilli()
	b.TimeHold = b.TimeStampRelease - b.TimeStampPressed

	currentParams := b.getParamsLocked(elem)
	minPressed := config.ToIntDefault(currentParams["minPressed"], 0)
	mode := config.ToString(currentParams["minPressedMode"])
	if mode == "" {
		mode = MinPressedImmediate
	}

	if minPressed > 0 && int(b.TimeHold) < minPressed {
		if mode == MinPressedDelayed {
			b.Index = b.IndexBeforePress
			b.Event = "released"
			b.Mu.Unlock()
			return false
		}
	}

	btnType := config.ToString(b.Params["type"])
	if btnType != ButtonTypeToggle {
		b.Index--
	}

	if b.EnforcedIndex >= 0 && b.EnforcedIndex != b.Index {
		b.Index = b.EnforcedIndex
	}
	if len(b.Keys) > 0 {
		if b.Index < 0 {
			b.Index = len(b.Keys) - 1
		}
		b.Index %= len(b.Keys)
		b.Params["state"] = b.Keys[b.Index]
	}
	b.Event = "released"
	targetIdx := b.Index
	b.Mu.Unlock()

	b.runCommandAtIndex(targetIdx, "released")
	return true
}

// Rotated applies a rotary encoder delta to the button's bounded "value"
// parameter and runs any configured rotation actions.
func (b *Button) Rotated(delta int) bool {
	b.Mu.Lock()
	if b.getCurrentElementLocked() == nil {
		b.Mu.Unlock()
		return false
	}
	b.Event = "rotated"
	curVal := config.ToFloatDefault(b.Params["value"], 50)
	minVal := config.ToFloatDefault(b.Params["min"], 0)
	maxVal := config.ToFloatDefault(b.Params["max"], 100)
	b.Params["value"] = config.CalcDelta(curVal, float64(delta), minVal, maxVal)
	b.lastLocalValueUpdate = b.now()
	targetIdx := b.Index
	b.Mu.Unlock()

	b.runCommandAtIndex(targetIdx, "rotated")
	return true
}

// ButtonStateChanged updates enforced state or blink attributes when notified
// of an external state change (such as an OPC UA node update).
func (b *Button) ButtonStateChanged(buttonID int, attribute, nodeid string, val interface{}) {
	if val == nil {
		return
	}
	b.Mu.Lock()
	defer b.Mu.Unlock()

	if attribute == "nodeid" && nodeid == config.ToString(b.Params["nodeid"]) {
		b.Index = 0
		b.EnforcedIndex = 0
		valStr := config.ToString(val)
		for i, k := range b.Keys {
			if valStr == k {
				b.EnforcedIndex = i
				break
			}
		}
		b.Index = b.EnforcedIndex
		if len(b.Keys) > 0 && b.Index >= 0 && b.Index < len(b.Keys) {
			b.Params["state"] = b.Keys[b.Index]
		}
		b.Inversed = false
		b.PressActive = false
		mergedParams := b.getParamsLocked(b.getCurrentElementLocked())
		if f, ok := config.ToFloat(val); ok && (isTruthyBlink(mergedParams["levelBar"]) || len(b.Keys) <= 1) {
			minVal := config.ToFloatDefault(mergedParams["min"], 0)
			maxVal := config.ToFloatDefault(mergedParams["max"], 100)
			if f < minVal {
				f = minVal
			} else if f > maxVal {
				f = maxVal
			}
			curVal := config.ToFloatDefault(b.Params["value"], 50)
			if !b.lastLocalValueUpdate.IsZero() && b.now().Sub(b.lastLocalValueUpdate) < b.echoSuppressDuration() {
				if f == curVal {
					b.lastLocalValueUpdate = time.Time{}
				}
			} else {
				b.Params["value"] = f
				b.lastLocalValueUpdate = time.Time{}
			}
		}
	}

	if attribute == "blink" {
		b.EnforcedBlink = isTruthyBlink(val)
	}

	if attribute == "borderNodeid" && nodeid == config.ToString(b.Params["borderNodeid"]) {
		b.EnforcedBorderValue = normalizeNodeValue(val)
		b.HasBorderValue = true
	}

	if attribute == "indicatorNodeid" && nodeid == config.ToString(b.Params["indicatorNodeid"]) {
		b.EnforcedIndicatorValue = normalizeNodeValue(val)
		b.HasIndicatorValue = true
	}
}

// normalizeNodeValue converts an external node payload into a normalized string
// representation, mapping booleans to "true"/"false" and falling back to config.ToString.
func normalizeNodeValue(val interface{}) string {
	if bVal, ok := val.(bool); ok {
		if bVal {
			return "true"
		}
		return "false"
	}
	return config.ToString(val)
}

// TouchMove tracks touch coordinates, updates directional movement flags, and
// adjusts the bounded "touchvalue" parameter on vertical movement.
func (b *Button) TouchMove(x, y float64) bool {
	b.Mu.Lock()
	defer b.Mu.Unlock()

	delta := 0.0
	curX := config.ToFloatDefault(b.Params["x"], 0)
	curY := config.ToFloatDefault(b.Params["y"], 0)
	if x > curX {
		b.Params["moveRight"] = true
		b.Params["moveLeft"] = false
	} else if x < curX {
		b.Params["moveRight"] = false
		b.Params["moveLeft"] = true
	}

	if y > curY {
		b.Params["moveDown"] = true
		b.Params["moveUp"] = false
		delta = -1
	} else if y < curY {
		b.Params["moveDown"] = false
		b.Params["moveUp"] = true
		delta = 1
	}

	b.Params["x"] = x
	b.Params["y"] = y

	baseTouchVal := config.ToFloatDefault(b.Params["touchvalue"], config.ToFloatDefault(b.Params["value"], 50))
	minVal := config.ToFloatDefault(b.Params["min"], 0)
	maxVal := config.ToFloatDefault(b.Params["max"], 100)
	b.Params["touchvalue"] = config.CalcDelta(baseTouchVal, delta, minVal, maxVal)
	return false
}

// runCommandAtIndex evaluates event filters and dispatches profile, brightness,
// vibration, Shell, HTTP, and OPC UA actions for the state at idx.
func (b *Button) runCommandAtIndex(idx int, eventType string) {
	b.Mu.RLock()
	var elem map[string]interface{}
	if idx >= 0 && idx < len(b.Keys) {
		elem = b.States[b.Keys[idx]]
	}
	params := b.getParamsLocked(elem)
	if idx >= 0 && idx < len(b.Keys) {
		params["state"] = b.Keys[idx]
	}
	params["event"] = eventType
	params["pressed"] = eventType == "pressed"
	params["released"] = eventType == "released"
	params["rotated"] = eventType == "rotated"
	ifaces := b.Ifaces
	b.Mu.RUnlock()

	if params == nil {
		return
	}
	filterStr := config.ToString(params["filter"])
	if filterStr != "" && filterStr != eventType {
		// Allow rotary events to transmit data even when a click filter ("pressed"/"released")
		// is configured (typically inherited from profile parameters).
		if !(eventType == "rotated" && (filterStr == "pressed" || filterStr == "released")) {
			return
		}
	}

	if ifaces != nil {
		if profVal, exists := params["profile"]; exists && profVal != nil && config.ToString(profVal) != "" {
			ifaces.EmitProfileEvent(interfaces.ProfileEvent{
				Type:  "profileChanged",
				Value: profVal,
			})
		}
		if brightVal, exists := params["brightness"]; exists && brightVal != nil && config.ToString(brightVal) != "" {
			ifaces.EmitProfileEvent(interfaces.ProfileEvent{
				Type:  "brightnessChanged",
				Value: brightVal,
			})
		}
		minPressed := config.ToIntDefault(params["minPressed"], 0)
		if vibVal, exists := params["vibrate"]; exists && vibVal != nil && vibVal != "" && vibVal != false && minPressed <= 0 {
			ifaces.EmitProfileEvent(interfaces.ProfileEvent{
				Type:  "vibrate",
				Value: vibVal,
			})
		}

		if cmdVal, hasCmd := params["cmd"]; hasCmd && ifaces.Shell != nil {
			_, _ = ifaces.Shell.Call(config.ToString(cmdVal), params)
		}
		if httpVal, hasHTTP := params["http"]; hasHTTP && ifaces.HTTP != nil {
			_, _ = ifaces.HTTP.Call(config.ToString(httpVal), params)
		}
		if opcuaVal, hasOPCUA := params["opcua"]; hasOPCUA && ifaces.OPCUA != nil {
			_, _ = ifaces.OPCUA.Call(config.ToString(opcuaVal), params)
		}
	}
}
