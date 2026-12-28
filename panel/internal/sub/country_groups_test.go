package sub

import (
	"encoding/json"
	"slices"
	"testing"

	"gopkg.in/yaml.v3"
)

func countryNode(name, country string) Entry {
	e := node(name)
	e.Country = country
	return e
}

func TestClashCountryGroups(t *testing.T) {
	entries := []Entry{
		countryNode("JP-AWS-VLESS", "JP"),
		countryNode("HK-YunYoo-VLESS", "HK"),
		countryNode("US-Rak-VLESS", "US"),
		countryNode("HK-Xiyun-VLESS", "hk"),
		countryNode("SG-AWS-VLESS", "SG"),
		countryNode("无国家", ""),
	}
	raw, err := Clash(entries, testRules, nil)
	if err != nil {
		t.Fatal(err)
	}
	var cfg struct {
		ProxyGroups []struct {
			Name, Type string
			Proxies    []string
		} `yaml:"proxy-groups"`
	}
	if err := yaml.Unmarshal(raw, &cfg); err != nil {
		t.Fatal(err)
	}
	byName := map[string][]string{}
	types := map[string]string{}
	var order []string
	for _, g := range cfg.ProxyGroups {
		byName[g.Name] = g.Proxies
		types[g.Name] = g.Type
		order = append(order, g.Name)
	}
	wantOrder := []string{groupAuto, "🇭🇰香港", "🇺🇸美国", "🇯🇵日本", "🇸🇬新加坡", groupProxy}
	if !slices.Equal(order[:len(wantOrder)], wantOrder) {
		t.Fatalf("group order = %q, want prefix %q", order, wantOrder)
	}
	for _, name := range wantOrder[1:5] {
		if types[name] != "url-test" {
			t.Errorf("%s type = %s, want url-test", name, types[name])
		}
	}
	if !slices.Equal(byName["🇭🇰香港"], []string{"HK-YunYoo-VLESS", "HK-Xiyun-VLESS"}) {
		t.Errorf("香港 members = %q", byName["🇭🇰香港"])
	}
	if !slices.Equal(byName["🇯🇵日本"], []string{"JP-AWS-VLESS"}) {
		t.Errorf("日本 members = %q", byName["🇯🇵日本"])
	}
	main := byName[groupProxy]
	wantMain := []string{groupAuto, "🇭🇰香港", "🇺🇸美国", "🇯🇵日本", "🇸🇬新加坡"}
	if !slices.Equal(main[:len(wantMain)], wantMain) {
		t.Fatalf("节点选择 head = %q, want %q", main, wantMain)
	}
	if !slices.Contains(main, "无国家") {
		t.Error("entry without country missing from 节点选择")
	}
}

// A scoped user only gets groups for countries they actually have nodes in.
func TestCountryGroupsScoped(t *testing.T) {
	entries := []Entry{
		countryNode("HK-YunYoo-VLESS", "HK"),
		countryNode("US-PP-VLESS", "US"),
	}
	raw, err := Clash(entries, testRules, nil)
	if err != nil {
		t.Fatal(err)
	}
	var cfg struct {
		ProxyGroups []struct{ Name string } `yaml:"proxy-groups"`
	}
	if err := yaml.Unmarshal(raw, &cfg); err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, g := range cfg.ProxyGroups {
		names = append(names, g.Name)
	}
	if slices.Contains(names, "🇯🇵日本") || slices.Contains(names, "🇸🇬新加坡") {
		t.Fatalf("scoped user got extra country groups: %q", names)
	}
	if !slices.Contains(names, "🇭🇰香港") || !slices.Contains(names, "🇺🇸美国") {
		t.Fatalf("scoped user missing country groups: %q", names)
	}
}

func TestSingBoxCountryGroups(t *testing.T) {
	entries := []Entry{
		countryNode("HK-YunYoo-VLESS", "HK"),
		countryNode("JP-AWS-VLESS", "JP"),
	}
	raw, err := SingBox(entries, testRules, nil)
	if err != nil {
		t.Fatal(err)
	}
	var cfg struct {
		Outbounds []struct {
			Type, Tag string
			Outbounds []string
		}
	}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		t.Fatal(err)
	}
	byTag := map[string]struct {
		Type      string
		Outbounds []string
	}{}
	for _, ob := range cfg.Outbounds {
		byTag[ob.Tag] = struct {
			Type      string
			Outbounds []string
		}{ob.Type, ob.Outbounds}
	}
	hk, ok := byTag["🇭🇰香港"]
	if !ok || hk.Type != "urltest" || !slices.Equal(hk.Outbounds, []string{"HK-YunYoo-VLESS"}) {
		t.Fatalf("sing-box 香港 = %+v ok=%v", hk, ok)
	}
	main := byTag[groupProxy].Outbounds
	wantMain := []string{groupAuto, "🇭🇰香港", "🇯🇵日本"}
	if !slices.Equal(main[:len(wantMain)], wantMain) {
		t.Fatalf("sing-box 节点选择 head = %q, want %q", main, wantMain)
	}
}
