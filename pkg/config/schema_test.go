package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestParseTypedAppConfigAndProfiles verifies that the repository's config.yaml
// and referenced profile files parse, validate, and populate ApplicationConfig.Schema
// and each Profile.Schema.
func TestParseTypedAppConfigAndProfiles(t *testing.T) {
	appCfgPath := filepath.Join("..", "..", "config", "config.yaml")
	doc, err := ParseTypedAppConfigFile(appCfgPath)
	if err != nil {
		t.Fatalf("expected valid typed app config, got error: %v", err)
	}
	if doc.Application != "SmartHome Hub" {
		t.Fatalf("unexpected application name: %q", doc.Application)
	}
	if len(doc.Profiles) != 2 {
		t.Fatalf("expected 2 profiles, got %d", len(doc.Profiles))
	}

	app := NewApplicationConfig()
	if !app.LoadFromFile(appCfgPath) {
		t.Fatalf("ApplicationConfig.LoadFromFile(%s) failed", appCfgPath)
	}
	if app.Schema == nil {
		t.Fatalf("expected app.Schema to be populated")
	}
	for _, prof := range app.Profiles {
		if prof.Schema == nil {
			t.Fatalf("expected profile %q Schema to be populated", prof.Name)
		}
	}
}

// TestTypedConfigRejectsInvalidDocuments verifies that strict YAML/JSON decoding
// and validation reject unknown fields, type mismatches, duplicate profile names,
// invalid hex colors, invalid filter enums, inverted min/max bounds, and empty control states.
func TestTypedConfigRejectsInvalidDocuments(t *testing.T) {
	appCases := []struct {
		name    string
		yaml    string
		wantErr string
	}{
		{
			name: "unknown top-level field",
			yaml: `
application: "Demo"
unknownAttribute: true
profiles:
  - name: "lights"
    file: "config/profile-lights.yaml"
`,
			wantErr: "field unknownAttribute not found",
		},
		{
			name: "wrong type for columns",
			yaml: `
application: "Demo"
columns: "four"
profiles:
  - name: "lights"
    file: "config/profile-lights.yaml"
`,
			wantErr: "cannot unmarshal !!str `four` into int",
		},
		{
			name: "duplicate profile name",
			yaml: `
application: "Demo"
profiles:
  - name: "lights"
    file: "config/profile-lights.yaml"
  - name: "lights"
    file: "config/profile-sockets.yaml"
`,
			wantErr: "duplicate profile name \"lights\"",
		},
	}

	for _, tc := range appCases {
		t.Run("App_"+tc.name, func(t *testing.T) {
			_, err := ParseTypedAppConfigBytes([]byte(tc.yaml))
			if err == nil {
				t.Fatalf("expected error containing %q, got nil", tc.wantErr)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("expected error containing %q, got: %v", tc.wantErr, err)
			}
		})
	}

	profileCases := []struct {
		name    string
		yaml    string
		wantErr string
	}{
		{
			name: "unknown field in control spec",
			yaml: `
profile: "Test"
parameters:
  hostname: "localhost"
touch:
  center:
    "0":
      invalidProp: 123
      states:
        off:
          color: "#000000"
`,
			wantErr: "field invalidProp not found",
		},
		{
			name: "invalid hex color in state",
			yaml: `
profile: "Test"
parameters:
  hostname: "localhost"
touch:
  center:
    "0":
      states:
        off:
          color: "not-a-hex"
`,
			wantErr: "invalid hex color \"not-a-hex\"",
		},
		{
			name: "invalid filter enum",
			yaml: `
profile: "Test"
parameters:
  hostname: "localhost"
touch:
  center:
    "0":
      params:
        filter: "doubleclick"
      states:
        off:
          color: "#000000"
`,
			wantErr: "invalid event filter \"doubleclick\"",
		},
		{
			name: "min greater than max",
			yaml: `
profile: "Test"
parameters:
  hostname: "localhost"
touch:
  center:
    "0":
      params:
        min: 100
        max: 10
      states:
        off:
          color: "#000000"
`,
			wantErr: "min (100) cannot be greater than max (10)",
		},
		{
			name: "empty states in control",
			yaml: `
profile: "Test"
parameters:
  hostname: "localhost"
touch:
  center:
    "0":
      states: {}
`,
			wantErr: "must define at least one state in 'states'",
		},
	}

	for _, tc := range profileCases {
		t.Run("Profile_"+tc.name, func(t *testing.T) {
			_, err := ParseTypedProfileBytes([]byte(tc.yaml))
			if err == nil {
				t.Fatalf("expected error containing %q, got nil", tc.wantErr)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("expected error containing %q, got: %v", tc.wantErr, err)
			}
		})
	}
}

// TestTypedProfileLevelBarSchemaValidation verifies that valid levelBar,
// levelColor, levelDirection, and levelText parameters decode and convert via
// ToMap, while invalid levelColor or levelDirection values are rejected.
func TestTypedProfileLevelBarSchemaValidation(t *testing.T) {
	validYAML := `
profile: "LevelBarTest"
parameters:
  hostname: "localhost"
touch:
  left:
    "0":
      params:
        color: "#1e293b"
        levelBar: true
        levelColor: "#22c55e"
        levelDirection: "bottom"
        levelText: "{value}%"
        min: 0
        max: 100
        value: 50
      states:
        default: {}
`
	doc, err := ParseTypedProfileBytes([]byte(validYAML))
	if err != nil {
		t.Fatalf("expected valid levelBar profile, got error: %v", err)
	}
	ctrl := doc.Touch.Left["0"]
	if ctrl == nil || ctrl.Params == nil {
		t.Fatalf("expected touch.left.0 params to be populated")
	}
	m := ctrl.Params.ToMap()
	if m["levelBar"] != true || m["levelColor"] != "#22c55e" || m["levelDirection"] != "bottom" || m["levelText"] != "{value}%" {
		t.Fatalf("unexpected ToMap() output for levelBar fields: %+v", m)
	}

	invalidCases := []struct {
		name    string
		yaml    string
		wantErr string
	}{
		{
			name: "invalid levelColor",
			yaml: `
profile: "LevelBarBadColor"
parameters:
  hostname: "localhost"
touch:
  left:
    "0":
      params:
        levelBar: true
        levelColor: "green"
      states:
        default: {}
`,
			wantErr: "expected #RRGGBB",
		},
		{
			name: "invalid levelDirection",
			yaml: `
profile: "LevelBarBadDir"
parameters:
  hostname: "localhost"
touch:
  left:
    "0":
      params:
        levelBar: true
        levelDirection: "diagonal"
      states:
        default: {}
`,
			wantErr: "bottom, top, left, right",
		},
	}

	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ParseTypedProfileBytes([]byte(tc.yaml))
			if err == nil {
				t.Fatalf("expected error containing %q, got nil", tc.wantErr)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("expected error containing %q, got: %v", tc.wantErr, err)
			}
		})
	}
}

// TestTypedAndUntypedTextFormattingValidation verifies schema decoding, ToMap,
// schema validation, and ValidateProfileData warnings for fontSize, fontWeight,
// and textRotation.
func TestTypedAndUntypedTextFormattingValidation(t *testing.T) {
	validYAML := `
profile: "TextFormatTest"
parameters:
  hostname: "localhost"
  fontSize: 16
  fontWeight: "normal"
  textRotation: 0
touch:
  right:
    "0":
      params:
        text: "POWER"
        fontSize: 32
        fontWeight: "Bold"
        textRotation: -90
        textAlign: "center"
        textBaseline: "middle"
      states:
        default: {}
`
	doc, err := ParseTypedProfileBytes([]byte(validYAML))
	if err != nil {
		t.Fatalf("expected valid text formatting profile, got error: %v", err)
	}
	ctrl := doc.Touch.Right["0"]
	if ctrl == nil || ctrl.Params == nil {
		t.Fatalf("expected touch.right.0 params to be populated")
	}
	m := ctrl.Params.ToMap()
	if m["fontSize"] != float64(32) || m["fontWeight"] != "Bold" || m["textRotation"] != -90 {
		t.Fatalf("unexpected ToMap() output for text formatting fields: %+v", m)
	}

	// Untyped validator should report zero issues for valid text formatting
	validPath := filepath.Join(t.TempDir(), "valid-profile.yaml")
	if err := os.WriteFile(validPath, []byte(validYAML), 0o600); err != nil {
		t.Fatal(err)
	}
	parsedMap, err := ParseConfigFileSafe(validPath)
	if err != nil {
		t.Fatalf("ParseConfigFileSafe failed: %v", err)
	}
	issues := ValidateProfileData(parsedMap, ValidateOptions{FileName: "profile.yaml"})
	for _, iss := range issues {
		if strings.Contains(iss.Path, "fontSize") || strings.Contains(iss.Path, "fontWeight") || strings.Contains(iss.Path, "textRotation") {
			t.Fatalf("unexpected validation issue for valid text formatting: %+v", iss)
		}
	}

	invalidCases := []struct {
		name      string
		yaml      string
		wantErr   string
		warnField string
	}{
		{
			name: "fontSize zero",
			yaml: `
profile: "BadFontSizeZero"
parameters:
  hostname: "localhost"
touch:
  right:
    "0":
      params:
        fontSize: 0
      states:
        default: {}
`,
			wantErr:   "fontSize: must be > 0 and <= 200",
			warnField: "fontSize",
		},
		{
			name: "fontSize too large",
			yaml: `
profile: "BadFontSizeLarge"
parameters:
  hostname: "localhost"
touch:
  right:
    "0":
      params:
        fontSize: 250
      states:
        default: {}
`,
			wantErr:   "fontSize: must be > 0 and <= 200",
			warnField: "fontSize",
		},
		{
			name: "invalid fontWeight",
			yaml: `
profile: "BadFontWeight"
parameters:
  hostname: "localhost"
touch:
  right:
    "0":
      params:
        fontWeight: "heavy"
      states:
        default: {}
`,
			wantErr:   "invalid font weight \"heavy\"",
			warnField: "fontWeight",
		},
		{
			name: "invalid textRotation",
			yaml: `
profile: "BadTextRotation"
parameters:
  hostname: "localhost"
touch:
  right:
    "0":
      params:
        textRotation: 45
      states:
        default: {}
`,
			wantErr:   "invalid text rotation 45",
			warnField: "textRotation",
		},
	}

	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ParseTypedProfileBytes([]byte(tc.yaml))
			if err == nil {
				t.Fatalf("expected typed schema error containing %q, got nil", tc.wantErr)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("expected typed schema error containing %q, got: %v", tc.wantErr, err)
			}

			casePath := filepath.Join(t.TempDir(), tc.name+".yaml")
			if writeErr := os.WriteFile(casePath, []byte(tc.yaml), 0o600); writeErr != nil {
				t.Fatal(writeErr)
			}
			rawMap, parseErr := ParseConfigFileSafe(casePath)
			if parseErr != nil {
				t.Fatalf("ParseConfigFileSafe failed: %v", parseErr)
			}
			valIssues := ValidateProfileData(rawMap, ValidateOptions{FileName: "profile.yaml"})
			found := false
			for _, iss := range valIssues {
				if strings.Contains(iss.Path, tc.warnField) {
					found = true
					break
				}
			}
			if !found {
				t.Fatalf("expected ValidateProfileData issue for %q, got %+v", tc.warnField, valIssues)
			}
		})
	}
}

// TestExtendedCenterButtonFormattingValidation verifies schema decoding, ToMap,
// schema validation, and ValidateProfileData warnings for textOutlineColor,
// textOutlineWidth, textOffsetX, textOffsetY, borderColor, and borderWidth.
func TestExtendedCenterButtonFormattingValidation(t *testing.T) {
	validYAML := `
profile: "ExtendedFormatTest"
parameters:
  hostname: "localhost"
touch:
  center:
    "0":
      params:
        text: "BTN"
        textOutlineColor: "#000000"
        textOutlineWidth: 2
        textOffsetX: -4
        textOffsetY: 6.5
        borderColor: "#ffffff"
        borderWidth: 3
      states:
        default: {}
`
	doc, err := ParseTypedProfileBytes([]byte(validYAML))
	if err != nil {
		t.Fatalf("expected valid extended formatting profile, got error: %v", err)
	}
	ctrl := doc.Touch.Center["0"]
	if ctrl == nil || ctrl.Params == nil {
		t.Fatalf("expected touch.center.0 params to be populated")
	}
	m := ctrl.Params.ToMap()
	if m["textOutlineColor"] != "#000000" || m["textOutlineWidth"] != 2 ||
		m["textOffsetX"] != float64(-4) || m["textOffsetY"] != 6.5 ||
		m["borderColor"] != "#ffffff" || m["borderWidth"] != 3 {
		t.Fatalf("unexpected ToMap() output for extended formatting fields: %+v", m)
	}

	validPath := filepath.Join(t.TempDir(), "valid-ext.yaml")
	if err := os.WriteFile(validPath, []byte(validYAML), 0o600); err != nil {
		t.Fatal(err)
	}
	parsedMap, err := ParseConfigFileSafe(validPath)
	if err != nil {
		t.Fatalf("ParseConfigFileSafe failed: %v", err)
	}
	issues := ValidateProfileData(parsedMap, ValidateOptions{FileName: "profile.yaml"})
	for _, iss := range issues {
		for _, fld := range []string{"textOutlineColor", "textOutlineWidth", "textOffsetX", "textOffsetY", "borderColor", "borderWidth"} {
			if strings.Contains(iss.Path, fld) {
				t.Fatalf("unexpected validation issue for valid extended formatting: %+v", iss)
			}
		}
	}

	invalidCases := []struct {
		name      string
		yaml      string
		wantErr   string
		warnField string
	}{
		{
			name: "invalid textOutlineColor",
			yaml: `
profile: "BadOutlineColor"
parameters:
  hostname: "localhost"
touch:
  center:
    "0":
      params:
        textOutlineColor: "black"
      states:
        default: {}
`,
			wantErr:   "textOutlineColor: invalid hex color",
			warnField: "textOutlineColor",
		},
		{
			name: "textOutlineWidth out of range",
			yaml: `
profile: "BadOutlineWidth"
parameters:
  hostname: "localhost"
touch:
  center:
    "0":
      params:
        textOutlineWidth: 8
      states:
        default: {}
`,
			wantErr:   "textOutlineWidth: must be between 0 and 5",
			warnField: "textOutlineWidth",
		},
		{
			name: "invalid borderColor",
			yaml: `
profile: "BadBorderColor"
parameters:
  hostname: "localhost"
touch:
  center:
    "0":
      params:
        borderColor: "#123"
      states:
        default: {}
`,
			wantErr:   "borderColor: invalid hex color",
			warnField: "borderColor",
		},
		{
			name: "borderWidth out of range",
			yaml: `
profile: "BadBorderWidth"
parameters:
  hostname: "localhost"
touch:
  center:
    "0":
      params:
        borderWidth: 15
      states:
        default: {}
`,
			wantErr:   "borderWidth: must be between 0 and 10",
			warnField: "borderWidth",
		},
	}

	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ParseTypedProfileBytes([]byte(tc.yaml))
			if err == nil {
				t.Fatalf("expected typed schema error containing %q, got nil", tc.wantErr)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("expected typed schema error containing %q, got: %v", tc.wantErr, err)
			}

			casePath := filepath.Join(t.TempDir(), tc.name+".yaml")
			if writeErr := os.WriteFile(casePath, []byte(tc.yaml), 0o600); writeErr != nil {
				t.Fatal(writeErr)
			}
			rawMap, parseErr := ParseConfigFileSafe(casePath)
			if parseErr != nil {
				t.Fatalf("ParseConfigFileSafe failed: %v", parseErr)
			}
			valIssues := ValidateProfileData(rawMap, ValidateOptions{FileName: "profile.yaml"})
			found := false
			for _, iss := range valIssues {
				if strings.Contains(iss.Path, tc.warnField) {
					found = true
					break
				}
			}
			if !found {
				t.Fatalf("expected ValidateProfileData issue for %q, got %+v", tc.warnField, valIssues)
			}
		})
	}
}

// TestBorderAndIndicatorSchemaValidation verifies schema decoding, ToMap,
// schema validation, and ValidateProfileData checks for borderNodeid,
// borderColors, indicatorNodeid, indicatorColors, indicatorPosition, and
// indicatorRadius.
func TestBorderAndIndicatorSchemaValidation(t *testing.T) {
	validYAML := `
profile: "IndicatorTest"
parameters:
  hostname: "localhost"
touch:
  center:
    "0":
      params:
        borderNodeid: "ns=2;s=Port.{key}.Link"
        borderColors:
          "true": "#22c55e"
          "false": "#ef4444"
        indicatorNodeid: "ns=2;s=Port.{key}.Poe"
        indicatorColors:
          "true": "#ffaa00"
          "default": "#333333"
        indicatorPosition: "bottom-left"
        indicatorRadius: 6
      states:
        default: {}
`
	doc, err := ParseTypedProfileBytes([]byte(validYAML))
	if err != nil {
		t.Fatalf("expected valid border/indicator profile, got error: %v", err)
	}
	m := doc.Touch.Center["0"].Params.ToMap()
	if m["borderNodeid"] != "ns=2;s=Port.{key}.Link" ||
		m["indicatorNodeid"] != "ns=2;s=Port.{key}.Poe" ||
		m["indicatorPosition"] != "bottom-left" ||
		m["indicatorRadius"] != 6 {
		t.Fatalf("unexpected ToMap() output: %+v", m)
	}
	bc, _ := m["borderColors"].(map[string]string)
	ic, _ := m["indicatorColors"].(map[string]string)
	if bc["true"] != "#22c55e" || ic["true"] != "#ffaa00" {
		t.Fatalf("unexpected color maps in ToMap(): border=%+v indicator=%+v", bc, ic)
	}

	validPath := filepath.Join(t.TempDir(), "valid-ind.yaml")
	if err := os.WriteFile(validPath, []byte(validYAML), 0o600); err != nil {
		t.Fatal(err)
	}
	parsedMap, err := ParseConfigFileSafe(validPath)
	if err != nil {
		t.Fatalf("ParseConfigFileSafe failed: %v", err)
	}
	issues := ValidateProfileData(parsedMap, ValidateOptions{FileName: "profile.yaml"})
	for _, iss := range issues {
		for _, fld := range []string{"borderNodeid", "borderColors", "indicatorNodeid", "indicatorColors", "indicatorPosition", "indicatorRadius"} {
			if strings.Contains(iss.Path, fld) {
				t.Fatalf("unexpected validation issue for valid border/indicator fields: %+v", iss)
			}
		}
	}

	invalidCases := []struct {
		name      string
		yaml      string
		wantErr   string
		warnField string
	}{
		{
			name: "invalid borderColors hex",
			yaml: `
profile: "BadBorderColors"
parameters:
  hostname: "localhost"
touch:
  center:
    "0":
      params:
        borderColors:
          "true": "green"
      states:
        default: {}
`,
			wantErr:   "borderColors.true: invalid hex color",
			warnField: "borderColors.true",
		},
		{
			name: "invalid indicatorPosition",
			yaml: `
profile: "BadIndicatorPos"
parameters:
  hostname: "localhost"
touch:
  center:
    "0":
      params:
        indicatorPosition: "center"
      states:
        default: {}
`,
			wantErr:   "indicatorPosition: invalid position",
			warnField: "indicatorPosition",
		},
		{
			name: "negative indicatorRadius",
			yaml: `
profile: "BadIndicatorRadius"
parameters:
  hostname: "localhost"
touch:
  center:
    "0":
      params:
        indicatorRadius: -1
      states:
        default: {}
`,
			wantErr:   "indicatorRadius: must be >= 0",
			warnField: "indicatorRadius",
		},
	}

	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ParseTypedProfileBytes([]byte(tc.yaml))
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("expected error containing %q, got %v", tc.wantErr, err)
			}
			casePath := filepath.Join(t.TempDir(), tc.name+".yaml")
			if writeErr := os.WriteFile(casePath, []byte(tc.yaml), 0o600); writeErr != nil {
				t.Fatal(writeErr)
			}
			rawMap, parseErr := ParseConfigFileSafe(casePath)
			if parseErr != nil {
				t.Fatalf("ParseConfigFileSafe failed: %v", parseErr)
			}
			valIssues := ValidateProfileData(rawMap, ValidateOptions{FileName: "profile.yaml"})
			found := false
			for _, iss := range valIssues {
				if strings.Contains(iss.Path, tc.warnField) {
					found = true
					break
				}
			}
			if !found {
				t.Fatalf("expected ValidateProfileData issue for %q, got %+v", tc.warnField, valIssues)
			}
		})
	}
}
