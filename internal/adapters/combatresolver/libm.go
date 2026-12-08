package combatresolver

import (
	_ "embed"
	"fmt"
	"strings"

	lua "github.com/yuin/gopher-lua"
)

// detmathSource is the phone engine's deterministic libm, byte-identical to
// client/ota/src/app/gxb/battle/detmath.lua (CLIENT_BATTLE_DETERMINISTIC_MATH_V1
// rule 1). LuaJIT and gopher-lua run the same source, so battle arithmetic is
// bit-identical on both sides.
//
//go:embed detmath.lua
var detmathSource string

// installLibm replaces the host math functions the battle simulation reaches
// with the shared Lua implementations.
func installLibm(state *lua.LState) error {
	chunk, err := state.Load(strings.NewReader(detmathSource), "detmath.lua")
	if err != nil {
		return fmt.Errorf("combatresolver: detmath load: %w", err)
	}
	state.Push(chunk)
	if err = state.PCall(0, 1, nil); err != nil {
		return fmt.Errorf("combatresolver: detmath run: %w", err)
	}
	module, isTable := state.Get(-1).(*lua.LTable)
	state.Pop(1)
	if !isTable {
		return fmt.Errorf("combatresolver: detmath did not return a table")
	}
	mathTable := state.GetGlobal("math").(*lua.LTable)
	for _, name := range []string{"pow", "log", "atan2"} {
		function := state.GetField(module, name)
		if function.Type() != lua.LTFunction {
			return fmt.Errorf("combatresolver: detmath lacks %s", name)
		}
		state.SetField(mathTable, name, function)
	}
	return nil
}
