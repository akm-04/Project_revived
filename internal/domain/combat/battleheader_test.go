package combat

import (
	"strings"
	"testing"
)

func TestParseBattleHeaderGrammar(t *testing.T) {
	hex64 := strings.Repeat("ab", 32)
	valid := "GXB_CLIENT_ENGINE_V1;" + hex64
	validV0 := "GXB_CLIENT_ENGINE_V0;" + hex64
	validV9999 := "GXB_CLIENT_ENGINE_V9999;" + hex64
	validV01 := "GXB_CLIENT_ENGINE_V01;" + hex64
	tooManyDigits := "GXB_CLIENT_ENGINE_V10000;" + hex64
	uppercaseHex := "GXB_CLIENT_ENGINE_V1;" + strings.ToUpper(hex64)
	sixtyThree := "GXB_CLIENT_ENGINE_V1;" + hex64[:63]
	sixtyFive := "GXB_CLIENT_ENGINE_V1;" + hex64 + "a"
	invalidHex := "GXB_CLIENT_ENGINE_V1;" + hex64[:63] + "g"
	oversized := valid + strings.Repeat("0", MaxBattleHeaderBytes-len(valid)+1)
	exactly96 := valid + strings.Repeat("0", MaxBattleHeaderBytes-len(valid))
	trailingSpace := valid + " "
	leadingSpace := " " + valid
	trailingNewline := valid + "\n"
	lowercaseABI := "gxb_client_engine_v1;" + hex64
	noDigits := "GXB_CLIENT_ENGINE_V;" + hex64
	noSeparator := "GXB_CLIENT_ENGINE_V1" + hex64
	extraSeparator := valid + ";"

	cases := []struct {
		name      string
		values    []string
		engineABI string
		corpusID  string
		ok        bool
	}{
		{"valid", []string{valid}, "GXB_CLIENT_ENGINE_V1", hex64, true},
		{"valid v0", []string{validV0}, "GXB_CLIENT_ENGINE_V0", hex64, true},
		{"valid four digits", []string{validV9999}, "GXB_CLIENT_ENGINE_V9999", hex64, true},
		{"valid leading zero", []string{validV01}, "GXB_CLIENT_ENGINE_V01", hex64, true},
		{"missing", nil, "", "", false},
		{"empty list", []string{}, "", "", false},
		{"empty value", []string{""}, "", "", false},
		{"two identical headers", []string{valid, valid}, "", "", false},
		{"two different headers", []string{valid, validV9999}, "", "", false},
		{"oversized 97 bytes", []string{oversized}, "", "", false},
		{"96 bytes cannot match", []string{exactly96}, "", "", false},
		{"five abi digits", []string{tooManyDigits}, "", "", false},
		{"uppercase hex", []string{uppercaseHex}, "", "", false},
		{"63 hex", []string{sixtyThree}, "", "", false},
		{"65 hex", []string{sixtyFive}, "", "", false},
		{"non hex character", []string{invalidHex}, "", "", false},
		{"trailing space", []string{trailingSpace}, "", "", false},
		{"leading space", []string{leadingSpace}, "", "", false},
		{"trailing newline", []string{trailingNewline}, "", "", false},
		{"lowercase abi", []string{lowercaseABI}, "", "", false},
		{"abi without digits", []string{noDigits}, "", "", false},
		{"missing separator", []string{noSeparator}, "", "", false},
		{"extra separator", []string{extraSeparator}, "", "", false},
		{"only abi", []string{"GXB_CLIENT_ENGINE_V1"}, "", "", false},
		{"only separator", []string{";" + hex64}, "", "", false},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			engineABI, corpusID, ok := ParseBattleHeader(testCase.values)
			if engineABI != testCase.engineABI || corpusID != testCase.corpusID || ok != testCase.ok {
				t.Fatalf("ParseBattleHeader(%q) = (%q, %q, %v), want (%q, %q, %v)",
					testCase.values, engineABI, corpusID, ok, testCase.engineABI, testCase.corpusID, testCase.ok)
			}
		})
	}
}

func TestParseBattleHeaderMeasuredLength(t *testing.T) {
	hex64 := strings.Repeat("ab", 32)
	valid := "GXB_CLIENT_ENGINE_V1;" + hex64
	if len(valid) != 85 {
		t.Fatalf("valid header length = %d, want 85", len(valid))
	}
	if MaxBattleHeaderBytes != 96 {
		t.Fatalf("MaxBattleHeaderBytes = %d, want 96", MaxBattleHeaderBytes)
	}
	if _, _, ok := ParseBattleHeader([]string{valid + strings.Repeat(" ", 10)}); ok {
		t.Fatal("a 95-byte value with trailing spaces parsed as valid")
	}
	if _, _, ok := ParseBattleHeader([]string{valid + strings.Repeat(" ", 11)}); ok {
		t.Fatal("a 96-byte value with trailing spaces parsed as valid")
	}
	if _, _, ok := ParseBattleHeader([]string{valid + strings.Repeat(" ", 12)}); ok {
		t.Fatal("a 97-byte value parsed as valid")
	}
}
