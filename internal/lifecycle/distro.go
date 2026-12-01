package lifecycle

import (
	_ "embed"
	"encoding/json"
	"net/url"
	"regexp"
	"strings"
)

//go:embed distro-packages.json
var distroPackages []byte

type packageFamily struct {
	Product            string   `json:"product"`
	Packages           []string `json:"packages"`
	VersionPattern     string   `json:"versionPattern,omitempty"`
	VersionReplacement string   `json:"versionReplacement,omitempty"`
	patterns           []*regexp.Regexp
	version            *regexp.Regexp
}

var packageFamilies = loadPackageFamilies()

func loadPackageFamilies() []packageFamily {
	var families []packageFamily
	if err := json.Unmarshal(distroPackages, &families); err != nil {
		panic(err)
	}
	for i := range families {
		f := &families[i]
		if !productSlug.MatchString(f.Product) || len(f.Packages) == 0 {
			panic("invalid bundled lifecycle package family")
		}
		for _, pattern := range f.Packages {
			if !strings.HasPrefix(pattern, "^") || !strings.HasSuffix(pattern, "$") {
				panic("lifecycle package patterns must be anchored")
			}
			f.patterns = append(f.patterns, regexp.MustCompile(pattern))
		}
		if f.VersionPattern != "" {
			if !strings.HasPrefix(f.VersionPattern, "^") || !strings.HasSuffix(f.VersionPattern, "$") {
				panic("lifecycle version patterns must be anchored")
			}
			f.version = regexp.MustCompile(f.VersionPattern)
		}
	}
	return families
}

func distroIdentity(purl string) (ecosystem, name string, ok bool) {
	if !strings.HasPrefix(purl, "pkg:") {
		return "", "", false
	}
	ecosystem, rest, found := strings.Cut(strings.TrimPrefix(Identity(purl), "pkg:"), "/")
	if !found {
		return "", "", false
	}
	switch ecosystem {
	case "deb", "rpm", "apk", "alpm", "ebuild":
	default:
		return "", "", false
	}
	name, err := url.PathUnescape(rest[strings.LastIndex(rest, "/")+1:])
	return ecosystem, name, err == nil && name != "" && !strings.Contains(name, "/")
}

type familyMatch struct {
	family       *packageFamily
	major, minor string
}

func splitPackage(name string) (familyMatch, bool) {
	var out familyMatch
	for i := range packageFamilies {
		f := &packageFamilies[i]
		for _, pattern := range f.patterns {
			parts := pattern.FindStringSubmatch(name)
			if parts == nil {
				continue
			}
			if out.family != nil && out.family.Product != f.Product {
				return familyMatch{}, false
			}
			out.family = f
			if index := pattern.SubexpIndex("major"); index >= 0 && parts[index] != "" {
				out.major = parts[index]
			}
			if index := pattern.SubexpIndex("minor"); index >= 0 && parts[index] != "" {
				out.minor = parts[index]
			}
		}
	}
	return out, out.family != nil
}

func (m familyMatch) normalize(version string) (string, bool) {
	if m.family.version != nil {
		if !m.family.version.MatchString(version) {
			return "", false
		}
		version = m.family.version.ReplaceAllString(version, m.family.VersionReplacement)
	}
	parts := strings.Split(version, ".")
	if !numericVersion.MatchString(version) || m.major != "" && parts[0] != m.major || m.minor != "" && (len(parts) < 2 || parts[1] != m.minor) {
		return "", false
	}
	return version, true
}

var distroEpoch = regexp.MustCompile(`^[0-9]+:`)
var distroRevision = regexp.MustCompile(`^[0-9][A-Za-z0-9.+~_]*$`)
var prereleaseRevision = regexp.MustCompile(`(?i)(?:^|[._+~])(?:alpha|beta|rc|pre|preview|snapshot)[0-9]*(?:[._+~]|$)`)
var debianRepack = regexp.MustCompile(`\+(?:dfsg|ds)[0-9]*(?:\.[0-9]+)*$`)
var apkRevision = regexp.MustCompile(`-r[0-9]+$`)

// Strip only packaging syntax belonging to the PURL ecosystem. A generic or
// language package with a SemVer prerelease never takes this path. Upstream
// prerelease markers survive and cannot acquire stable-cycle support dates.
func normalizeDistroVersion(ecosystem, version string) string {
	version = distroEpoch.ReplaceAllString(version, "")
	switch ecosystem {
	case "deb", "rpm", "alpm":
		if i := strings.LastIndex(version, "-"); i >= 0 {
			revision := version[i+1:]
			if !distroRevision.MatchString(revision) || prereleaseRevision.MatchString(revision) {
				return ""
			}
			version = version[:i]
		}
		if ecosystem == "deb" {
			version = debianRepack.ReplaceAllString(version, "")
		}
	case "apk", "ebuild":
		version = apkRevision.ReplaceAllString(version, "")
	}
	return version
}
