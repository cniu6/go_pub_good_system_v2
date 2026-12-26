package sys

import "testing"

func TestStripTablePrefix(t *testing.T) {
	cases := []struct {
		name   string
		table  string
		prefix string
		want   string
		wantOk bool
	}{
		{name: "strip matched prefix", table: "biz_order", prefix: "biz_", want: "order", wantOk: true},
		{name: "non matching prefix", table: "hg_user", prefix: "biz_", want: "", wantOk: false},
		{name: "empty suffix after prefix", table: "biz_", prefix: "biz_", want: "", wantOk: false},
		{name: "empty prefix keeps table", table: "hg_user", prefix: "", want: "hg_user", wantOk: true},
		{name: "empty table with prefix", table: "biz_", prefix: "biz_", want: "", wantOk: false},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, ok := stripTablePrefix(c.table, c.prefix)
			if got != c.want || ok != c.wantOk {
				t.Fatalf("stripTablePrefix(%q, %q) = (%q, %v), want (%q, %v)", c.table, c.prefix, got, ok, c.want, c.wantOk)
			}
		})
	}
}

func TestCheckGenTableName(t *testing.T) {
	valid := []string{"sys_user", "_tmp_table1", "T1", "hg_biz_order_2026"}
	for _, table := range valid {
		if err := checkGenTableName(table); err != nil {
			t.Errorf("checkGenTableName(%q) unexpected error: %v", table, err)
		}
	}

	invalid := []string{"", "a; DROP TABLE x--", `a"b`, "a'b", "a b", "1table", "schema.table", "表名"}
	for _, table := range invalid {
		if err := checkGenTableName(table); err == nil {
			t.Errorf("checkGenTableName(%q) expected error, got nil", table)
		}
	}
}
