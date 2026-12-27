package sub

import (
	"strings"
	"testing"

	"github.com/Zayvian/veyra-panel/internal/store"
)

// mihomo rejects a vmess proxy whose alterId is unset instead of defaulting
// it to 0, so the Clash form must always carry alterId: 0 and a name.
func TestClashVMessCarriesAlterIDZeroAndName(t *testing.T) {
	out, err := Clash([]Entry{{
		Name: "HK-YY-VMESS", Protocol: store.ProtoVMess,
		Address: "103.246.245.109", Port: 8551,
		UUID: "00000000-0000-4000-8000-000000000000", SNI: "www.microsoft.com",
	}}, "", Groups{})
	if err != nil {
		t.Fatalf("clash: %v", err)
	}
	s := string(out)
	if !strings.Contains(s, "name: HK-YY-VMESS") {
		t.Errorf("vmess proxy missing name:\n%s", s)
	}
	if !strings.Contains(s, "alterId: 0") {
		t.Errorf("vmess proxy missing alterId: 0:\n%s", s)
	}
}
