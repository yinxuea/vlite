package core

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"
)

type goldenNatural struct {
	NaturalCmpSort   goldenSort   `json:"natural_cmp_sort"`
	CompareNamesSort goldenSort   `json:"compare_names_sort"`
	CmpPairs         []goldenPair `json:"cmp_pairs"`
	DisplayPath      []goldenPath `json:"display_path"`
}

type goldenSort struct {
	Input    []string `json:"input"`
	Expected []string `json:"expected"`
}

type goldenPair struct {
	A        string `json:"a"`
	B        string `json:"b"`
	Expected int    `json:"expected"`
}

type goldenPath struct {
	Input    string `json:"input"`
	Expected string `json:"expected"`
}

func loadGoldenNatural(t *testing.T) goldenNatural {
	t.Helper()
	data, err := os.ReadFile("../../testdata/golden_natural.json")
	if err != nil {
		t.Fatalf("读黄金夹具失败: %v", err)
	}
	var g goldenNatural
	if err := json.Unmarshal(data, &g); err != nil {
		t.Fatalf("解析黄金夹具失败: %v", err)
	}
	return g
}

func TestNaturalCmpSort(t *testing.T) {
	g := loadGoldenNatural(t)
	got := SortNatural(g.NaturalCmpSort.Input)
	if !reflect.DeepEqual(got, g.NaturalCmpSort.Expected) {
		t.Errorf("natural_cmp 排序: got %v, want %v", got, g.NaturalCmpSort.Expected)
	}
}

func TestCompareNamesSort(t *testing.T) {
	g := loadGoldenNatural(t)
	got := SortNames(g.CompareNamesSort.Input)
	if !reflect.DeepEqual(got, g.CompareNamesSort.Expected) {
		t.Errorf("compare_names 排序: got %v, want %v", got, g.CompareNamesSort.Expected)
	}
}

func TestNaturalCmpPairs(t *testing.T) {
	g := loadGoldenNatural(t)
	for _, p := range g.CmpPairs {
		if got := NaturalCmp(p.A, p.B); got != p.Expected {
			t.Errorf("NaturalCmp(%q, %q) = %d, want %d", p.A, p.B, got, p.Expected)
		}
	}
}

func TestDisplayPath(t *testing.T) {
	g := loadGoldenNatural(t)
	for _, p := range g.DisplayPath {
		if got := DisplayPath(p.Input); got != p.Expected {
			t.Errorf("DisplayPath(%q) = %q, want %q", p.Input, got, p.Expected)
		}
	}
}

// TestNaturalCmpCaseInsensitive 补充 Rust 测试里"大小写不敏感"断言，
// 覆盖 golden 之外的边界（数字段排文本段前）。
func TestNaturalCmpCaseInsensitive(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"A2.png", "a10.png", -1},
		{"a1.png", "ab.png", -1},
		{"a1.png", "a1.png", 0},
	}
	for _, c := range cases {
		if got := NaturalCmp(c.a, c.b); got != c.want {
			t.Errorf("NaturalCmp(%q, %q) = %d, want %d", c.a, c.b, got, c.want)
		}
	}
}
