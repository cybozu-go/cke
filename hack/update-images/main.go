package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// image is an entry of images.json. Keep the JSON fields in sync with imageSpec in internal/images/images.go.
type image struct {
	Repository string `json:"repository"`
	TagPrefix  string `json:"tag_prefix,omitempty"` // e.g. "1.36": use only the tags such as "1.36.6.1"
	Tag        string `json:"tag"`
	Digest     string `json:"digest"`
}

// versionTag matches version tags such as "1.35.9.1".
var versionTag = regexp.MustCompile(`^\d+(\.\d+)+$`)

// tagPrefix matches tag prefixes such as "1.36".
var tagPrefix = regexp.MustCompile(`^\d+(\.\d+)*$`)

// hasTagPrefix reports whether the tag starts with the prefix by the dot-separated components,
// e.g. "1.36.6.1" has the prefix "1.36" but "1.360.1" does not.
func hasTagPrefix(tag, prefix string) bool {
	return prefix == "" || tag == prefix || strings.HasPrefix(tag, prefix+".")
}

// compareVersions compares dot-separated numeric versions.
// Both a and b must match versionTag.
func compareVersions(a, b string) int {
	as := strings.Split(a, ".")
	bs := strings.Split(b, ".")
	for i := 0; i < len(as) && i < len(bs); i++ {
		an, _ := strconv.Atoi(as[i])
		bn, _ := strconv.Atoi(bs[i])
		if an != bn {
			return an - bn
		}
	}
	return len(as) - len(bs)
}

type packageVersion struct {
	Name     string `json:"name"` // digest e.g. "sha256:abc..."
	Metadata struct {
		Container struct {
			Tags []string `json:"tags"`
		} `json:"container"`
	} `json:"metadata"`
}

// fetchLatest queries the GitHub Packages API (via gh CLI) for the highest
// version tag of img, returning the tag and its digest.
func fetchLatest(img *image) (tag, digest string, err error) {
	withoutRegistry, _ := strings.CutPrefix(img.Repository, "ghcr.io/")
	org, pkg, ok := strings.Cut(withoutRegistry, "/")
	if !ok {
		return "", "", fmt.Errorf("invalid repository %q: expected ghcr.io/org/package", img.Repository)
	}

	apiPath := fmt.Sprintf("/orgs/%s/packages/container/%s/versions?per_page=100",
		org, url.PathEscape(pkg))

	cmd := exec.Command("gh", "api", apiPath, "--paginate")
	cmd.Stderr = os.Stderr
	out, err := cmd.Output()
	if err != nil {
		return "", "", fmt.Errorf("gh api failed for %s: %w", img.Repository, err)
	}

	var versions []packageVersion
	dec := json.NewDecoder(bytes.NewReader(out))
	for dec.More() {
		var page []packageVersion
		if err := dec.Decode(&page); err != nil {
			return "", "", fmt.Errorf("failed to decode response for %s: %w", img.Repository, err)
		}
		versions = append(versions, page...)
	}

	for _, v := range versions {
		for _, t := range v.Metadata.Container.Tags {
			if !versionTag.MatchString(t) || !hasTagPrefix(t, img.TagPrefix) {
				continue
			}
			if tag == "" || compareVersions(t, tag) > 0 {
				tag = t
				digest = v.Name
			}
		}
	}
	if tag == "" {
		return "", "", fmt.Errorf("no version tag found for %s with the prefix %q", img.Repository, img.TagPrefix)
	}

	return tag, digest, nil
}

// main updates images.json given as the argument.
// It sets the latest tag and digest to each image and prints the result to the standard output.
// To add an image, add an entry that has only the repository.
func main() {
	if len(os.Args) != 2 {
		fmt.Fprintf(os.Stderr, "usage: %s images.json\n", os.Args[0])
		os.Exit(2)
	}
	if err := run(os.Args[1]); err != nil {
		fmt.Fprintln(os.Stderr, "Error:", err)
		os.Exit(1)
	}
}

func run(path string) error {
	input, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var groups map[string]map[string]*image
	if err := json.Unmarshal(input, &groups); err != nil {
		return fmt.Errorf("failed to parse %s: %w", path, err)
	}

	// Fetch the latest version once per repository and tag prefix.
	type key struct{ repository, tagPrefix string }
	latest := make(map[key]*image)
	for _, groupName := range slices.Sorted(maps.Keys(groups)) {
		for _, name := range slices.Sorted(maps.Keys(groups[groupName])) {
			img := groups[groupName][name]
			if img == nil || img.Repository == "" {
				return fmt.Errorf("%s.%s has no repository", groupName, name)
			}
			if img.TagPrefix != "" && !tagPrefix.MatchString(img.TagPrefix) {
				return fmt.Errorf("%s.%s has an invalid tag_prefix %q", groupName, name, img.TagPrefix)
			}
			k := key{img.Repository, img.TagPrefix}
			if l, ok := latest[k]; ok {
				img.Tag, img.Digest = l.Tag, l.Digest
				continue
			}
			tag, digest, err := fetchLatest(img)
			if err != nil {
				return fmt.Errorf("failed to fetch latest for %s: %w", img.Repository, err)
			}
			fmt.Fprintf(os.Stderr, "%s.%s %s:%s (%s)\n", groupName, name, img.Repository, tag, digest)
			img.Tag, img.Digest = tag, digest
			latest[k] = img
		}
	}

	// encoding/json sorts the keys, so the output is stable.
	data, err := json.MarshalIndent(groups, "", "  ")
	if err != nil {
		return err
	}
	// The caller redirects the output to images.json.
	fmt.Printf("%s\n", data)
	return nil
}
