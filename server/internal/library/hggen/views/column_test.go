package views

import (
	"context"
	"strings"
	"testing"

	"github.com/gogf/gf/v2/database/gdb"
	"hotgo/internal/consts"
	"hotgo/internal/library/hggen/internal/cmd/gendao"
	"hotgo/internal/model/input/sysin"
)

func TestCleanPgDefault(t *testing.T) {
	cases := []struct {
		expr   string
		want   string
		wantOk bool
	}{
		{`''::character varying`, "", true},
		{`'abc'::character varying`, "abc", true},
		{`'it''s'::text`, "it's", true},
		{`'a b'`, "a b", true},
		{`'2024-01-01 00:00:00+08'::timestamp with time zone`, "2024-01-01 00:00:00+08", true},
		{`'1.50'::numeric(10,2)`, "1.50", true},
		{`'-1'::integer`, "-1", true},
		{`NULL::character varying`, "", false},
		{`NULL`, "", false},
		{`nextval('hg_test_seq'::regclass)`, "", false},
		{`now()`, "", false},
		{`CURRENT_TIMESTAMP`, "", false},
		{`0`, "0", true},
		{`1`, "1", true},
		{`3.14`, "3.14", true},
		{`0::smallint`, "0", true},
		{`true`, "true", true},
		{`false`, "false", true},
		{`1::integer + 2`, "", false},
		{`'a'::text || 'b'`, "", false},
		{`'x'::text::varchar`, "", false},
		{`'abc'::character varying(10)`, "abc", true},
		{`'{}'::jsonb`, "{}", true},
		{`'x'::text[]`, "x", true},
		{`1e3`, "1e3", true},
		{`-1.2E-3`, "-1.2E-3", true},
		{`2E+5`, "2E+5", true},
		{`.5`, ".5", true},
		{`1.`, "1.", true},
		{`+7`, "+7", true},
	}
	for _, c := range cases {
		got, ok := cleanPgDefault(c.expr)
		if got != c.want || ok != c.wantOk {
			t.Errorf("cleanPgDefault(%q) = (%q, %v), want (%q, %v)", c.expr, got, ok, c.want, c.wantOk)
		}
	}
}

func TestDoTableColumnsBindsMetadata(t *testing.T) {
	cases := []struct {
		name     string
		dbType   string
		dbName   string
		wantArgs []any
	}{
		{name: "mysql", dbType: "mysql", dbName: "hotgo", wantArgs: []any{"hotgo", "sys_user"}},
		{name: "pgsql", dbType: consts.DBPgsql, dbName: "hotgo", wantArgs: []any{"sys_user"}},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			conf := &gdb.ConfigNode{Type: c.dbType, Name: c.dbName}
			sql, args := tableColumnsSQL(conf, "sys_user")
			if !strings.Contains(sql, "?") {
				t.Fatalf("expected bound parameters in SQL: %q", sql)
			}
			if strings.Contains(sql, "sys_user") {
				t.Fatalf("table name should be bound, not concatenated: %q", sql)
			}
			if strings.Contains(sql, c.dbName) {
				t.Fatalf("schema name should be bound: %q", sql)
			}
			if len(args) != len(c.wantArgs) {
				t.Fatalf("args = %v, want %v", args, c.wantArgs)
			}
			for i := range args {
				if args[i] != c.wantArgs[i] {
					t.Fatalf("args = %v, want %v", args, c.wantArgs)
				}
			}
		})
	}
}

func TestTableColumnsSQLUsesCurrentSchema(t *testing.T) {
	sql, args := tableColumnsSQL(&gdb.ConfigNode{Type: consts.DBPgsql, Name: "hotgo"}, "sys_user")
	if !strings.Contains(sql, "current_schema()") {
		t.Fatalf("expected current_schema() in pgsql SQL: %q", sql)
	}
	if strings.Contains(sql, "'public'") {
		t.Fatalf("pgsql SQL must not hardcode 'public' schema: %q", sql)
	}
	if len(args) != 1 || args[0] != "sys_user" {
		t.Fatalf("unexpected args: %v", args)
	}
}

func TestDoTableColumnsRejectsInvalidTableName(t *testing.T) {
	_, err := DoTableColumns(context.Background(), &sysin.GenCodesColumnListInp{Table: "sys_user; DROP TABLE x"}, gendao.CGenDaoInput{})
	if err == nil || !strings.Contains(err.Error(), "非法的表名") {
		t.Fatalf("expected invalid table name error, got %v", err)
	}
}
