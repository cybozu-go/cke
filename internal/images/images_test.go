package images

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

func TestImageMatchesRef(t *testing.T) {
	t.Parallel()

	img := newImage("ghcr.io/cybozu/etcd", "3.6.11.1", "sha256:0123")
	tests := []struct {
		name string
		ref  string
		want bool
	}{
		{name: "full reference", ref: "ghcr.io/cybozu/etcd:3.6.11.1@sha256:0123", want: true},
		{name: "tag only from older CKE", ref: "ghcr.io/cybozu/etcd:3.6.11.1", want: true},
		{name: "other digest", ref: "ghcr.io/cybozu/etcd:3.6.11.1@sha256:4567", want: false},
		{name: "other tag", ref: "ghcr.io/cybozu/etcd:3.6.10.1", want: false},
		{name: "empty", ref: "", want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := img.MatchesRef(tt.ref); got != tt.want {
				t.Errorf("MatchesRef(%q) = %v, want %v", tt.ref, got, tt.want)
			}
		})
	}
}

func testDigest(c string) string {
	return "sha256:" + strings.Repeat(c, 64)
}

func testImageGroups(t *testing.T) imageGroups {
	t.Helper()

	groups, err := loadImages([]byte(`{
  "g2": {
    "b": {"repository": "example.com/b", "tag": "1.0", "digest": "` + testDigest("b") + `"},
    "a": {"repository": "example.com/a", "tag": "1.0", "digest": "` + testDigest("a") + `"}
  },
  "g1": {
    "a": {"repository": "example.com/a", "tag": "1.0", "digest": "` + testDigest("a") + `"},
    "c": {"repository": "example.com/c", "tag": "2.0", "digest": "` + testDigest("c") + `"}
  }
}`))
	if err != nil {
		t.Fatal(err)
	}
	return groups
}

func TestLoadImages(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		data string
		ok   bool
	}{
		{"valid", `{"g": {"a": {"repository": "r", "tag": "1", "digest": "` + testDigest("a") + `"}}}`, true},
		{"invalid JSON", `{`, false},
		{"no group", `{}`, false},
		{"no image in a group", `{"g": {}}`, false},
		{"no repository", `{"g": {"a": {"tag": "1", "digest": "` + testDigest("a") + `"}}}`, false},
		{"no tag", `{"g": {"a": {"repository": "r", "digest": "` + testDigest("a") + `"}}}`, false},
		{"invalid digest", `{"g": {"a": {"repository": "r", "tag": "1", "digest": "sha256:0123"}}}`, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			_, err := loadImages([]byte(tt.data))
			if (err == nil) != tt.ok {
				t.Errorf("loadImages() error = %v, want ok = %v", err, tt.ok)
			}
		})
	}
}

func TestImageGroupsMustGet(t *testing.T) {
	t.Parallel()

	groups := testImageGroups(t)
	if got, want := groups.mustGet("g1", "c").FullRef(), "example.com/c:2.0@"+testDigest("c"); got != want {
		t.Errorf("mustGet() = %q, want %q", got, want)
	}

	defer func() {
		if recover() == nil {
			t.Error("mustGet() of an undefined image did not panic")
		}
	}()
	groups.mustGet("g1", "b")
}

func TestImageGroupsList(t *testing.T) {
	t.Parallel()

	groups := testImageGroups(t)
	got := groups.list("g2")
	want := []Image{groups["g2"]["a"], groups["g2"]["b"]}
	if !slices.Equal(got, want) {
		t.Errorf("list() = %v, want %v", got, want)
	}
	if got := groups.list("undefined"); len(got) != 0 {
		t.Errorf("list() of an undefined group = %v, want empty", got)
	}
}

// refs() is sorted as strings and has no duplicates. "a" is in both groups.
func TestImageGroupsRefs(t *testing.T) {
	t.Parallel()

	want := []string{
		"example.com/a:1.0@" + testDigest("a"),
		"example.com/b:1.0@" + testDigest("b"),
		"example.com/c:2.0@" + testDigest("c"),
	}
	if got := testImageGroups(t).refs(); !slices.Equal(got, want) {
		t.Errorf("refs() = %v, want %v", got, want)
	}
}

// The tag of images.json matches its tag_prefix.
func TestImagesJSONTagPrefix(t *testing.T) {
	t.Parallel()

	var specs map[string]map[string]imageSpec
	if err := json.Unmarshal(imagesJSON, &specs); err != nil {
		t.Fatal(err)
	}
	for group, images := range specs {
		for name, s := range images {
			if s.TagPrefix != "" && s.Tag != s.TagPrefix && !strings.HasPrefix(s.Tag, s.TagPrefix+".") {
				t.Errorf("%s.%s: tag %q does not match tag_prefix %q", group, name, s.Tag, s.TagPrefix)
			}
		}
	}
}
