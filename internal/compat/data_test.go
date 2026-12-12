package compat

import (
	"encoding/json/jsontext"
	"errors"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

// golden is what marshalling sampleData must give: format first and every other key sorted,
// servers, releases and captures sorted by version as numbers, times in UTC to the second, the
// server's & left as it is, and a missing protocol, capture list or built_from written as null.
const golden = `{
  "format": 1,
  "before_protocol": {
    "sdk-go": [
      "sdk.events.v1",
      "sdk.profiles.v1"
    ]
  },
  "sdks": {
    "sdk-go": [
      {
        "built_from": {
          "first_server": "0.0.9",
          "how": "source",
          "proto_commit": "4b577f9e36044955bed2bb8cf15ec0c3",
          "pug_commit": "1156e3d406867fded35d2ab29de0b13e444ab789"
        },
        "protocol": null,
        "published": true,
        "retracted": false,
        "tagged": true,
        "time": "2026-11-30T12:27:28Z",
        "version": "0.0.3"
      },
      {
        "built_from": null,
        "protocol": {
          "format": 1,
          "requires": {
            "sdk.events.v1": 1
          },
          "optional": {}
        },
        "published": true,
        "retracted": false,
        "tagged": true,
        "time": "2026-12-16T10:00:00Z",
        "version": "0.1.0"
      }
    ]
  },
  "servers": [
    {
      "protocol": null,
      "shipped": false,
      "tested": null,
      "time": "2026-07-30T12:00:00Z",
      "version": "0.0.9"
    },
    {
      "protocol": {
        "format": 1,
        "packages": {
          "sdk.events.v1": {
            "minor": 1,
            "status": "served",
            "configurable": "S3 & MinIO"
          }
        }
      },
      "shipped": true,
      "tested": [
        "sdk-browser/0.0.9",
        "sdk-browser/0.0.10",
        "sdk-go/0.1.0"
      ],
      "time": "2026-08-01T12:00:00Z",
      "version": "0.0.10"
    }
  ]
}
`

func sampleData() *Data {
	ist := time.FixedZone("IST", 5*3600+1800)
	return &Data{
		Format:         Format,
		BeforeProtocol: map[string][]string{"sdk-go": {"sdk.profiles.v1", "sdk.events.v1"}},
		Servers: []Server{
			{
				Version:  "0.0.10",
				Time:     time.Date(2026, 8, 1, 17, 30, 0, 500_000_000, ist),
				Shipped:  true,
				Protocol: jsontext.Value(`{"format":1,"packages":{"sdk.events.v1":{"minor":1,"status":"served","configurable":"S3 & MinIO"}}}`),
				Tested:   []string{"sdk-go/0.1.0", "sdk-browser/0.0.10", "sdk-browser/0.0.9"},
			},
			{Version: "0.0.9", Time: time.Date(2026, 7, 30, 12, 0, 0, 0, time.UTC)},
		},
		SDKs: map[string][]Release{
			"sdk-go": {
				{
					Version:   "0.1.0",
					Time:      time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC),
					Tagged:    true,
					Published: true,
					Protocol:  jsontext.Value(`{"format":1,"requires":{"sdk.events.v1":1},"optional":{}}`),
				},
				{
					Version:   "0.0.3",
					Time:      time.Date(2026, 11, 30, 17, 57, 28, 0, ist),
					Tagged:    true,
					Published: true,
					BuiltFrom: &BuiltFrom{
						ProtoCommit: "4b577f9e36044955bed2bb8cf15ec0c3",
						PugCommit:   "1156e3d406867fded35d2ab29de0b13e444ab789",
						FirstServer: "0.0.9",
						How:         "source",
					},
				},
			},
		},
	}
}

func TestMarshalIsStable(t *testing.T) {
	d := sampleData()
	got, err := d.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != golden {
		t.Errorf("Marshal =\n%s\nwant\n%s", got, golden)
	}
	again, err := d.Marshal()
	if err != nil || string(again) != string(got) {
		t.Errorf("a second Marshal = %v, and differs: %v", err, string(again) != string(got))
	}
	// Marshal sorts a copy: the caller's data keeps its order and times.
	if s := d.Servers[0]; s.Version != "0.0.10" || s.Tested[0] != "sdk-go/0.1.0" || s.Time.Nanosecond() == 0 {
		t.Errorf("after Marshal, the first server = %+v, want 0.0.10 as it was given", s)
	}
}

func TestParseRoundTrip(t *testing.T) {
	d, err := Parse([]byte(golden))
	if err != nil {
		t.Fatal(err)
	}
	if p := d.Servers[0].Protocol; p != nil {
		t.Errorf("a null protocol parsed as %q, want nil", p)
	}
	got, err := d.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != golden {
		t.Errorf("Marshal(Parse(golden)) =\n%s\nwant\n%s", got, golden)
	}
}

// The golden file has one repo, so it can't tell maps sorted by key from maps in a lucky order.
func TestMarshalSortsRepos(t *testing.T) {
	repos := []string{"sdk-ruby", "sdk-android", "sdk-node", "sdk-browser", "sdk-go", "sdk-flutter", "sdk-ios", "sdk-crawlers"}
	d := &Data{Format: Format, BeforeProtocol: map[string][]string{}, SDKs: map[string][]Release{}}
	for _, repo := range repos {
		d.BeforeProtocol[repo] = []string{"sdk.events.v1"}
		d.SDKs[repo] = []Release{{Version: "0.0.1", Tagged: true}}
	}
	first, err := d.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	// The repos are the keys one level down: before_protocol's, then sdks'.
	var got []string
	for _, m := range regexp.MustCompile(`(?m)^    "([^"]+)":`).FindAllStringSubmatch(string(first), -1) {
		got = append(got, m[1])
	}
	sorted := slices.Sorted(slices.Values(repos))
	if want := slices.Concat(sorted, sorted); !slices.Equal(got, want) {
		t.Errorf("Marshal lists the repos as %v, want %v", got, want)
	}
	for range 10 {
		if again, err := d.Marshal(); err != nil || string(again) != string(first) {
			t.Fatalf("a later Marshal = %v, and differs: %v", err, string(again) != string(first))
		}
	}
}

// A protocol.json string keeps the escapes pug wrote it with, as the golden file keeps its &.
func TestMarshalKeepsProtocolStrings(t *testing.T) {
	d := &Data{Format: Format, Servers: []Server{{Version: "0.0.1", Protocol: jsontext.Value(`{"note":"S3 \/ MinIO"}`)}}}
	got, err := d.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	if want := `"note": "S3 \/ MinIO"`; !strings.Contains(string(got), want) {
		t.Errorf("Marshal =\n%s\nwant it to hold %s", got, want)
	}
}

func TestParseRejectsNewerFormat(t *testing.T) {
	// A newer leo may give the other keys another shape too: the format is still what's reported,
	// so that leo docs leaves the file alone rather than taking it for a broken one.
	for _, data := range []string{
		`{"format": 2}`,
		`{"format": 2, "servers": {"0.0.65": {}}}`,
		`{"format": 2, "sdks": {"sdk-go": {"0.1.0": {}}}}`,
	} {
		var format *FormatError
		if _, err := Parse([]byte(data)); !errors.As(err, &format) || format.Format != 2 {
			t.Errorf("Parse(%s) = %v, want a FormatError for format 2", data, err)
		}
	}
}

func TestParseEmpty(t *testing.T) {
	d, err := Parse(nil)
	if err != nil {
		t.Fatal(err)
	}
	if d.Format != Format || d.BeforeProtocol == nil || d.SDKs == nil || len(d.BeforeProtocol)+len(d.SDKs)+len(d.Servers) != 0 {
		t.Errorf("Parse(nil) = %+v, want format 1 and nothing else, with maps", d)
	}
}

func TestReleaseVersion(t *testing.T) {
	for _, tt := range []struct {
		tag  string
		want string
		ok   bool
	}{
		{"v0.1.0", "0.1.0", true},
		{"0.2.0", "0.2.0", true},
		{"v0.0.10", "0.0.10", true},
		{"v0.0.0-stage", "", false},
		{"v0.1.0-rc.1", "", false},
		// release.Version rejects a leading zero, and semver orders such a version with no other.
		{"v01.2.3", "", false},
		{"1.02.3", "", false},
		{"v1.2", "", false},
		{"latest", "", false},
	} {
		if got, ok := releaseVersion(tt.tag); got != tt.want || ok != tt.ok {
			t.Errorf("releaseVersion(%q) = %q, %v; want %q, %v", tt.tag, got, ok, tt.want, tt.ok)
		}
	}
}
