package control

import "testing"

func TestMergeScopedDevtoolsSecretMapsPrecedence(t *testing.T) {
	global := map[string]string{"A": "g", "B": "g"}
	team := map[string]string{"B": "t", "C": "t"}
	legacy := map[string]string{"C": "f", "D": "f"}
	agent := map[string]string{"D": "a", "E": "a"}
	out := mergeScopedDevtoolsSecretMaps(global, team, legacy, agent)
	if out["A"] != "g" || out["B"] != "t" || out["C"] != "f" || out["D"] != "a" || out["E"] != "a" {
		t.Fatalf("unexpected merge: %#v", out)
	}
}

func TestMergeScopedDevtoolsSecretMapsReservedDropped(t *testing.T) {
	out := mergeScopedDevtoolsSecretMaps(
		map[string]string{"AGENT_ID": "x"},
		nil,
		map[string]string{"AGENT_WORKSPACE": "y"},
		map[string]string{"OK": "z"},
	)
	if _, ok := out["AGENT_ID"]; ok {
		t.Fatal("AGENT_ID should be dropped")
	}
	if _, ok := out["AGENT_WORKSPACE"]; ok {
		t.Fatal("AGENT_WORKSPACE should be dropped")
	}
	if out["OK"] != "z" {
		t.Fatalf("want OK=z, got %#v", out)
	}
}
