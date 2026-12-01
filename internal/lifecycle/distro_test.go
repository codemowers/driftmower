package lifecycle

import (
	"encoding/json"
	"strings"
	"testing"
)

func distroCatalog(t *testing.T) []Product {
	t.Helper()
	const body = `[
	 {"name":"python","label":"Python","identifiers":[{"type":"purl","id":"pkg:deb/ubuntu/python3.6"}],"releases":[{"name":"2.7","isEol":true},{"name":"3.6","isEol":true,"eolFrom":"2021-12-23"},{"name":"3.11","isEol":false},{"name":"3.12","isEol":false}]},
	 {"name":"nodejs","releases":[{"name":"18","isEol":true},{"name":"108","isEol":false}]},
	 {"name":"ruby","releases":[{"name":"3.1","isEol":true}]},
	 {"name":"perl","releases":[{"name":"5.36","isEol":true},{"name":"5.38","isEol":false}]},
	 {"name":"php","releases":[{"name":"8.2","isEol":false}]},
	 {"name":"openssl","releases":[{"name":"0.9.8","isEol":true},{"name":"1.1.1","isEol":true},{"name":"3.0","isEol":false}]},
	 {"name":"sqlite","releases":[{"name":"3","isEol":false}]},
	 {"name":"postgresql","releases":[{"name":"15","isEol":false}]},
	 {"name":"go","releases":[{"name":"1.24","isEol":false}]}
	]`
	var products []Product
	if err := json.Unmarshal([]byte(body), &products); err != nil {
		t.Fatal(err)
	}
	return products
}

func TestDistroVersionsAndKnownSplitPackages(t *testing.T) {
	products := distroCatalog(t)
	rules, err := Rules(nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct{ purl, version, product, upstream, cycle string }{
		{"pkg:deb/ubuntu/python3.6", "3.6.9-2ubuntu0.1", "python", "3.6.9", "3.6"},
		{"pkg:deb/ubuntu/python3.6", "1:3.6.9-2ubuntu0.1", "python", "3.6.9", "3.6"},
		{"pkg:deb/ubuntu/python3.6", "3.6.9-1~18.04ubuntu2", "python", "3.6.9", "3.6"},
		{"pkg:deb/debian/libpython3.11-stdlib?arch=amd64&distro=debian-12", "3.11.2-6+deb12u6", "python", "3.11.2", "3.11"},
		{"pkg:deb/ubuntu/libpython3.11-minimal", "3.11.8-2ubuntu1", "python", "3.11.8", "3.11"},
		{"pkg:deb/ubuntu/libpython3.12t64", "3.12.3-4ubuntu0.1", "python", "3.12.3", "3.12"},
		{"pkg:deb/ubuntu/libpython3.12t64-dbg", "3.12.3-4ubuntu0.1", "python", "3.12.3", "3.12"},
		{"pkg:deb/debian/libpython3.11-dev", "3.11.2-6+b1", "python", "3.11.2", "3.11"},
		{"pkg:deb/debian/libpython3-stdlib", "3.11.2-1+b1", "python", "3.11.2", "3.11"},
		{"pkg:deb/debian/python3.11-venv", "3.11.2-6+deb12u6", "python", "3.11.2", "3.11"},
		{"pkg:rpm/redhat/python3.11-libs", "0:3.11.9-4.el9_5.2", "python", "3.11.9", "3.11"},
		{"pkg:rpm/fedora/python3-libs", "3.12.8-2.fc41", "python", "3.12.8", "3.12"},
		{"pkg:rpm/opensuse/python311-base", "3.11.9-150600.3.2.1", "python", "3.11.9", "3.11"},
		{"pkg:rpm/opensuse/libpython3_11-1_0", "3.11.9-150600.3.2.1", "python", "3.11.9", "3.11"},
		{"pkg:rpm/redhat/python27-libs", "2.7.18-4.el8", "python", "2.7.18", "2.7"},
		{"pkg:apk/alpine/python3", "3.12.8-r2", "python", "3.12.8", "3.12"},
		{"pkg:apk/alpine/python3-pyc", "3.12.8-r2", "python", "3.12.8", "3.12"},
		{"pkg:apk/wolfi/python-3.12", "3.12.8-r0", "python", "3.12.8", "3.12"},
		{"pkg:apk/wolfi/python3", "3.12.8-r0", "python", "3.12.8", "3.12"},
		{"pkg:alpm/arch/python", "3.12.8-1", "python", "3.12.8", "3.12"},
		{"pkg:ebuild/dev-lang/python", "3.12.8-r1", "python", "3.12.8", "3.12"},
		{"pkg:deb/debian/libnode108", "18.19.0+dfsg-6~deb12u2", "nodejs", "18.19.0", "18"},
		{"pkg:rpm/fedora/nodejs18-libs", "1:18.19.0-2.fc40", "nodejs", "18.19.0", "18"},
		{"pkg:deb/debian/libruby3.1", "1:3.1.6-3+deb12u1", "ruby", "3.1.6", "3.1"},
		{"pkg:rpm/redhat/ruby-libs", "3.1.6-2.el9", "ruby", "3.1.6", "3.1"},
		{"pkg:deb/debian/libperl5.36", "5.36.0-7+deb12u1", "perl", "5.36.0", "5.36"},
		{"pkg:deb/ubuntu/libperl5.38t64", "5.38.2-3.2build2", "perl", "5.38.2", "5.38"},
		{"pkg:deb/ubuntu/perl-modules-5.38", "5.38.2-3.2build2", "perl", "5.38.2", "5.38"},
		{"pkg:rpm/fedora/perl-libs", "4:5.36.0-2.fc40", "perl", "5.36.0", "5.36"},
		{"pkg:deb/debian/php8.2-common", "2:8.2.28-1+deb12u1", "php", "8.2.28", "8.2"},
		{"pkg:apk/alpine/php82-fpm", "8.2.28-r0", "php", "8.2.28", "8.2"},
		{"pkg:deb/debian/libapache2-mod-php8.2", "8.2.28-1", "php", "8.2.28", "8.2"},
		{"pkg:deb/debian/libssl3t64", "3.0.15-2", "openssl", "3.0.15", "3.0"},
		{"pkg:deb/ubuntu/libssl1.1", "1.1.1w-0ubuntu1", "openssl", "1.1.1w", "1.1.1"},
		{"pkg:deb/debian/libssl0.9.8", "0.9.8zh-1", "openssl", "0.9.8zh", "0.9.8"},
		{"pkg:rpm/redhat/openssl-libs", "1:1.1.1w-4.el8", "openssl", "1.1.1w", "1.1.1"},
		{"pkg:apk/alpine/libcrypto3", "3.0.15-r0", "openssl", "3.0.15", "3.0"},
		{"pkg:deb/debian/libsqlite3-0", "3.40.1-2+deb12u1", "sqlite", "3.40.1", "3"},
		{"pkg:deb/debian/libpq5", "15.10-0+deb12u1", "postgresql", "15.10", "15"},
		{"pkg:rpm/fedora/postgresql15-libs", "15.10-1.fc40", "postgresql", "15.10", "15"},
		{"pkg:deb/debian/postgresql-client-15", "15.10-1", "postgresql", "15.10", "15"},
		{"pkg:deb/debian/golang-1.24-src", "1.24.5-1", "go", "1.24.5", "1.24"},
		{"pkg:golang/stdlib", "go1.24.5", "go", "1.24.5", "1.24"},
	} {
		t.Run(tt.purl+"/"+tt.version, func(t *testing.T) {
			q := Query{PURL: tt.purl, Version: tt.version}
			got := Resolve(products, rules, []Query{q})[q.Key()]
			if got.Product != tt.product || got.UpstreamVersion != tt.upstream || got.Cycle != tt.cycle {
				t.Fatalf("got %+v; want product=%s upstream=%s cycle=%s", got, tt.product, tt.upstream, tt.cycle)
			}
			if tt.cycle == "3.6" && (got.State != "end-of-life" || got.EOL != "2021-12-23") {
				t.Fatalf("Python 3.6 EOL not resolved: %+v", got)
			}
		})
	}
}

func TestDistroNormalizationKeepsPrereleasesAndConflictingEvidenceUnknown(t *testing.T) {
	products := distroCatalog(t)
	rules, err := Rules(nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []Query{
		{"pkg:deb/debian/python3.11", "3.11.0~rc1-1"},
		{"pkg:rpm/fedora/python3.11-libs", "3.11.0~rc1-1.fc40"},
		{"pkg:rpm/fedora/python3.11-libs", "3.11.0-0.1.rc1.fc40"},
		{"pkg:apk/alpine/python3", "3.11.0_rc1-r0"},
		{"pkg:alpm/arch/python", "3.11.0rc1-1"},
		{"pkg:deb/ubuntu/python3.6", "3.6.9+really3.5.9-1"},
		{"pkg:deb/debian/libpython3.11-stdlib", "3.12.8-1"},
		{"pkg:deb/debian/libpython3.11t64", "3.12.8-1"},
		{"pkg:rpm/redhat/python39-libs", "3.11.9-1.el9"},
		{"pkg:deb/debian/libssl1.1", "3.0.15-1"},
		{"pkg:deb/debian/libssl3", "3.0.0a-1"},
		{"pkg:deb/debian/php8.2-common", "7.4.33-1"},
		{"pkg:deb/debian/libpython3.11-stdlib", ""},
	} {
		t.Run(tt.PURL+"/"+tt.Version, func(t *testing.T) {
			got := Resolve(products, rules, []Query{tt})[tt.Key()]
			if got.Cycle != "" || got.EOL != "" || got.State != "unknown" {
				t.Fatalf("uncertain evidence became supported: %+v", got)
			}
		})
	}
	for _, q := range []Query{
		{"pkg:pypi/python3.11", "3.11.8"}, {"pkg:npm/libpython3.11", "3.11.8"},
		{"pkg:deb/debian/python3-pip", "23.1.0-1"}, {"pkg:apk/alpine/py3-requests", "2.32.0-r0"},
		{"pkg:deb/debian/php8.2-redis", "6.0.2-1"}, {"pkg:deb/debian/postgresql-common", "248"},
		{"pkg:deb/debian/openjdk-17-jre-headless", "17.0.10-1"},
	} {
		if _, found := Resolve(products, rules, []Query{q})[q.Key()]; found {
			t.Fatalf("unrelated package acquired runtime policy: %+v", q)
		}
	}
}

func TestDistroCatalogAliasesAmbiguityAndConfiguredPrecedence(t *testing.T) {
	var products []Product
	if err := json.Unmarshal([]byte(`[{"name":"demo","identifiers":[{"type":"purl","id":"pkg:deb/debian/demo"},{"type":"purl","id":"pkg:deb/debian/demo"}],"releases":[{"name":"4.2","isEol":false}]}]`), &products); err != nil {
		t.Fatal(err)
	}
	q := Query{"pkg:apk/wolfi/demo", "4.2.1-r3"}
	out := Resolve(products, nil, []Query{q})
	if got := out[q.Key()]; got.Cycle != "4.2" || got.Mapping != "distro-purl" {
		t.Fatalf("cross-distro identifier not resolved: %+v", got)
	}
	products = append(products, Product{Name: "other", Identifiers: products[0].Identifiers})
	if _, found := Resolve(products, nil, []Query{q})[q.Key()]; found {
		t.Fatal("ambiguous catalog identity was guessed")
	}
	q = Query{"pkg:deb/debian/libpython3.11-stdlib", "3.11.2-1"}
	rules, err := Rules([]byte(`{"pkg:deb/debian/libpython3.11-stdlib":{"disabled":true}}`))
	if err != nil {
		t.Fatal(err)
	}
	if _, found := Resolve(distroCatalog(t), rules, []Query{q})[q.Key()]; found {
		t.Fatal("disabled rule was bypassed by family matching")
	}
	rules, err = Rules([]byte(`{"pkg:deb/debian/libpython3.11-stdlib":{"product":"ruby","cycle":"3.1"}}`))
	if err != nil {
		t.Fatal(err)
	}
	if got := Resolve(distroCatalog(t), rules, []Query{q})[q.Key()]; got.Product != "ruby" || got.Mapping != "mapping" {
		t.Fatalf("configured override lost precedence: %+v", got)
	}
}

func TestBundledFamilyPatternsAreSpecificAndAnchored(t *testing.T) {
	for _, f := range packageFamilies {
		for _, pattern := range f.Packages {
			if !strings.HasPrefix(pattern, "^") || !strings.HasSuffix(pattern, "$") {
				t.Fatalf("unanchored %s pattern %s", f.Product, pattern)
			}
		}
	}
}
