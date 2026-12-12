package compat

import (
	"slices"
	"strings"
	"testing"
)

func checkChanges(t *testing.T, base, next *Data, want ...string) {
	t.Helper()
	if got := Changes(base, next); !slices.Equal(got, want) {
		t.Errorf("Changes =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestChangesFirstCollection(t *testing.T) {
	base, err := Parse(nil)
	if err != nil {
		t.Fatal(err)
	}
	next := &Data{
		Format:  Format,
		Servers: []Server{{Version: "0.0.1", Shipped: true}, {Version: "0.0.2", Shipped: true}},
		SDKs: map[string][]Release{
			"sdk-go":  {{Version: "0.0.1", Tagged: true, Published: true}, {Version: "0.0.2", Tagged: true, Published: true}},
			"sdk-ios": {{Version: "0.0.1", Tagged: true, Published: true}},
		},
	}
	checkChanges(t, base, next, "every pug tag (2) and SDK version (3), collected for the first time")
}

func TestChangesListsWhatMoved(t *testing.T) {
	// Made up to give one line of each kind. New releases come oldest first: sdk-go's 0.1.0 was
	// tagged before sdk-flutter's 0.2.1.
	waiting := &BuiltFrom{ProtoCommit: protoCommit, PugCommit: pugCommit, How: "source"}
	found := &BuiltFrom{ProtoCommit: protoCommit, PugCommit: pugCommit, FirstServer: "0.0.70", How: "source"}
	base := &Data{
		Servers: []Server{{Version: "0.0.69"}},
		SDKs: map[string][]Release{
			"sdk-go":   {{Version: "0.1.1", Tagged: true, Published: true}},
			"sdk-ruby": {{Version: "0.2.0", Tagged: true, Published: true, BuiltFrom: waiting}},
		},
	}
	next := &Data{
		Servers: []Server{{Version: "0.0.69", Shipped: true}, {Version: "0.0.70", Shipped: true}, {Version: "0.0.71"}},
		SDKs: map[string][]Release{
			"sdk-flutter": {{Version: "0.2.1", Time: at("2026-12-02T10:00:00Z"), Tagged: true}},
			"sdk-go": {
				{Version: "0.1.0", Time: at("2026-12-01T10:00:00Z"), Tagged: true, Published: true},
				{Version: "0.1.1", Tagged: true, Published: true, Retracted: true},
			},
			"sdk-ruby": {{Version: "0.2.0", Tagged: true, Published: true, BuiltFrom: found}},
		},
	}
	checkChanges(t, base, next,
		"pug v0.0.70",
		"pug v0.0.71 (no image yet)",
		"pug v0.0.69 shipped its images",
		"sdk-go 0.1.0",
		"sdk-flutter 0.2.1 (not published yet)",
		"sdk-go 0.1.1 retracted",
		"sdk-ruby 0.2.0 now needs v0.0.70",
	)

	later := &Data{Servers: next.Servers, SDKs: map[string][]Release{
		"sdk-flutter": {{Version: "0.2.1", Time: at("2026-12-02T10:00:00Z"), Tagged: true, Published: true}},
		"sdk-go":      next.SDKs["sdk-go"],
		"sdk-ruby":    next.SDKs["sdk-ruby"],
	}}
	checkChanges(t, next, later, "sdk-flutter 0.2.1 reached its registry")
}

func TestChangesCoversTheRest(t *testing.T) {
	// The other edits a run can make, so a pull request never carries a change it doesn't name.
	// sdk-browser 0.1.9 was published before its tag came. sdk-ruby's first servers move: an
	// earlier server shipped since with 0.2.0's protos, and v0.0.70's tag, the only one with
	// 0.3.0's, is gone.
	on := func(first string) *BuiltFrom {
		return &BuiltFrom{ProtoCommit: protoCommit, PugCommit: pugCommit, FirstServer: first, How: "source"}
	}
	base := &Data{
		BeforeProtocol: map[string][]string{"sdk-go": {"sdk.events.v1"}},
		SDKs: map[string][]Release{
			"sdk-browser": {{Version: "0.1.9", Published: true}},
			"sdk-go":      {{Version: "0.1.1", Tagged: true, Published: true, Retracted: true}},
			"sdk-old":     {{Version: "0.0.1", Tagged: true, Published: true}},
			"sdk-ruby": {
				{Version: "0.2.0", Tagged: true, Published: true, BuiltFrom: on("0.0.70")},
				{Version: "0.3.0", Tagged: true, Published: true, BuiltFrom: on("0.0.70")},
			},
		},
	}
	next := &Data{
		BeforeProtocol: map[string][]string{"sdk-go": {"sdk.profiles.v1", "sdk.events.v1"}, "sdk-node": {"sdk.events.v1"}},
		SDKs: map[string][]Release{
			"sdk-browser": {{Version: "0.1.9", Tagged: true, Published: true, Protocol: []byte(`{"format":1}`)}},
			"sdk-go":      {{Version: "0.1.1", Tagged: true, Published: true}},
			"sdk-ruby": {
				{Version: "0.2.0", Tagged: true, Published: true, BuiltFrom: on("0.0.69")},
				{Version: "0.3.0", Tagged: true, Published: true, BuiltFrom: on("")},
			},
		},
	}
	checkChanges(t, base, next,
		"sdk-browser 0.1.9 got its tag",
		"sdk-go 0.1.1 no longer retracted",
		"sdk-ruby 0.2.0 now needs v0.0.69, instead of v0.0.70",
		"sdk-ruby 0.3.0 now waits for a server with its protos, instead of v0.0.70",
		"sdk-old: no longer a public pug-sdk repo, so its releases are gone",
		"sdk-go before_protocol: sdk.events.v1, sdk.profiles.v1",
		"sdk-node before_protocol: sdk.events.v1",
	)
	checkChanges(t, next, next)
}
