package addons

import "testing"

func TestUnknownModule(t *testing.T) {
	m := GetModule("missing-addon")
	if m != nil || IsInstall(m) {
		t.Fatal("unknown module reported as installed")
	}
	for _, operation := range []func(Module) error{Install, Upgrade, UnInstall} {
		if err := operation(m); err == nil {
			t.Fatal("unknown module must fail before querying the database")
		}
	}
}
