package registry

import (
	"bytes"
	"testing"
)

func TestEventRechargeboardJSONIsCopySafe(t *testing.T) {
	b, err := LoadBuiltinBundle()
	if err != nil {
		t.Fatal(err)
	}
	raw := b.EventRechargeboardJSON()
	if len(raw) == 0 {
		t.Fatal("empty rechargeboard payload")
	}
	raw[0] = 'X'
	if bytes.Equal(raw, b.EventRechargeboardJSON()) {
		t.Fatal("returned slice aliases the bundle payload")
	}
}
