package hggen

import (
	"testing"

	"github.com/gogf/gf/v2/frame/g"
)

func TestGetDaoConfigRejectsUnconfiguredGroup(t *testing.T) {
	previous := daoConfig
	t.Cleanup(func() { daoConfig = previous })
	daoConfig = []interface{}{g.Map{"group": "default", "link": "mysql:example"}}

	if _, err := GetDaoConfig("tenant"); err == nil {
		t.Fatal("unconfigured database group silently fell back to default")
	}
	config, err := GetDaoConfig("default")
	if err != nil || config.Group != "default" {
		t.Fatalf("configured group lookup: config=%+v err=%v", config, err)
	}
}
