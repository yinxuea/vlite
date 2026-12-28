package main

import (
	"encoding/json"
	"os"
	"regexp"
	"testing"

	"github.com/yinxuea/vlite-go/internal/core"
)

// 版本漂移守卫：mygo.json 的 version 必须与 core.Version 一致，
// 且符合 SemVer（两者是全仓库唯一需要同步的版本位置）。
func TestVersionConsistency(t *testing.T) {
	data, err := os.ReadFile("../../mygo.json")
	if err != nil {
		t.Fatalf("read mygo.json: %v", err)
	}
	var meta struct {
		Version string `json:"version"`
	}
	if err := json.Unmarshal(data, &meta); err != nil {
		t.Fatalf("parse mygo.json: %v", err)
	}
	if meta.Version != core.Version {
		t.Errorf("mygo.json version %q != core.Version %q", meta.Version, core.Version)
	}
	semver := regexp.MustCompile(`^\d+\.\d+\.\d+(-[0-9A-Za-z.-]+)?(\+[0-9A-Za-z.-]+)?$`)
	if !semver.MatchString(core.Version) {
		t.Errorf("core.Version %q is not valid SemVer", core.Version)
	}
	if core.VersionTag() != "v"+core.Version {
		t.Errorf("VersionTag() = %q, want v%s", core.VersionTag(), core.Version)
	}
	if core.BuildTag != "" && core.DisplayVersion() != "v"+core.Version+"-"+core.BuildTag {
		t.Errorf("DisplayVersion() = %q, want v%s-%s", core.DisplayVersion(), core.Version, core.BuildTag)
	}
}
