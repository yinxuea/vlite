package update

import "testing"

func TestParseVersion(t *testing.T) {
	cases := []struct {
		in      string
		want    Version
		wantErr bool
	}{
		{in: "0.1.4", want: Version{Major: 0, Minor: 1, Patch: 4}},
		{in: "v0.2.0", want: Version{Major: 0, Minor: 2, Patch: 0}},
		{in: "V1.2.3", want: Version{Major: 1, Minor: 2, Patch: 3}},
		{in: "1.2.3-beta.1", want: Version{Major: 1, Minor: 2, Patch: 3, Pre: []string{"beta", "1"}}},
		{in: "1.2.3+build.5", want: Version{Major: 1, Minor: 2, Patch: 3}},
		{in: "1.2.3-rc.1+exp.sha.5114f85", want: Version{Major: 1, Minor: 2, Patch: 3, Pre: []string{"rc", "1"}}},
		{in: "", wantErr: true},
		{in: "v", wantErr: true},
		{in: "1.2", wantErr: true},
		{in: "1.2.3.4", wantErr: true},
		{in: "1.2.x", wantErr: true},
		{in: "01.2.3", wantErr: true},
		{in: "1.2.3-", wantErr: true},
		{in: "1.2.3-beta..1", wantErr: true},
		{in: "1.2.3-01", wantErr: true},
		{in: "1.2.3-alpha.01", wantErr: true},
		{in: "1.2.3+", wantErr: true},
		{in: "vV1.2.3", wantErr: true},
	}
	for _, c := range cases {
		got, err := ParseVersion(c.in)
		if c.wantErr {
			if err == nil {
				t.Errorf("ParseVersion(%q) = %+v, want error", c.in, got)
			}
			continue
		}
		if err != nil {
			t.Errorf("ParseVersion(%q) error: %v", c.in, err)
			continue
		}
		if got.Major != c.want.Major || got.Minor != c.want.Minor || got.Patch != c.want.Patch {
			t.Errorf("ParseVersion(%q) = %+v, want %+v", c.in, got, c.want)
		}
		if len(got.Pre) != len(c.want.Pre) {
			t.Errorf("ParseVersion(%q).Pre = %v, want %v", c.in, got.Pre, c.want.Pre)
			continue
		}
		for i := range got.Pre {
			if got.Pre[i] != c.want.Pre[i] {
				t.Errorf("ParseVersion(%q).Pre = %v, want %v", c.in, got.Pre, c.want.Pre)
			}
		}
	}
}

func TestVersionCompare(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"0.1.4", "0.1.4", 0},
		{"0.1.4", "v0.1.4", 0},
		{"0.2.0", "0.1.4", 1},
		{"0.1.4", "0.1.10", -1},
		{"1.0.0", "0.99.99", 1},
		{"0.2.0-beta", "0.2.0", -1},
		{"0.2.0", "0.2.0-rc.1", 1},
		{"0.2.0-alpha", "0.2.0-beta", -1},
		{"0.2.0-beta.2", "0.2.0-beta.10", -1},
		{"0.2.0-beta.1", "0.2.0-beta", 1},
		{"0.2.0-1", "0.2.0-alpha", -1},
		{"0.2.0-alpha.1", "0.2.0-alpha.beta", -1},
		{"0.2.0+build1", "0.2.0+build2", 0},
	}
	for _, c := range cases {
		a, err := ParseVersion(c.a)
		if err != nil {
			t.Fatal(err)
		}
		b, err := ParseVersion(c.b)
		if err != nil {
			t.Fatal(err)
		}
		if got := a.Compare(b); got != c.want {
			t.Errorf("%s.Compare(%s) = %d, want %d", c.a, c.b, got, c.want)
		}
		if got := b.Compare(a); got != -c.want {
			t.Errorf("%s.Compare(%s) = %d, want %d", c.b, c.a, got, -c.want)
		}
	}
}

func TestIsNewer(t *testing.T) {
	cases := []struct {
		latest, current string
		want            bool
	}{
		{"v0.1.5", "0.1.4", true},
		{"v0.1.4", "0.1.4", false},
		{"v0.1.3", "0.1.4", false},
		{"v1.0.0", "0.9.9", true},
		{"v0.1.4-beta", "0.1.4", false},
	}
	for _, c := range cases {
		got, err := IsNewer(c.latest, c.current)
		if err != nil {
			t.Errorf("IsNewer(%q,%q) error: %v", c.latest, c.current, err)
			continue
		}
		if got != c.want {
			t.Errorf("IsNewer(%q,%q) = %v, want %v", c.latest, c.current, got, c.want)
		}
	}
	if _, err := IsNewer("not-a-version", "0.1.4"); err == nil {
		t.Error("IsNewer should reject an invalid remote version")
	}
	if _, err := IsNewer("v0.2.0", "bad"); err == nil {
		t.Error("IsNewer should reject an invalid current version")
	}
}
