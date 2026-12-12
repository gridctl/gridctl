package mcp

import (
	"encoding/json"
	"regexp"
	"sort"
	"strconv"
)

const (
	notCarriedBasisDeclared   = "declared"
	notCarriedBasisGeneration = "generation"
	notCarriedBasisProtocol   = "protocol"
	notCarriedBasisStripped   = "stripped"

	// maxNotCarriedExtensions is the number of extension entries reported
	// before the overflow row. The overflow row is extra.
	maxNotCarriedExtensions = 8

	// tasksNotCarriedLabel is the tasks row for a server that declares
	// Tasks and has no Tasks strip recorded. Task creation and the task
	// methods are relayed to the caller's single visible, single-replica
	// Tasks server; task status notifications on subscriptions/listen are
	// not. This function sees one server, so the label does not vary by
	// how many servers declare the extension.
	tasksNotCarriedLabel = "task status notifications (not relayed on subscriptions/listen)"

	notCarriedUnprintableExtension = "extension (unprintable identifier)"
	notCarriedUnprintableStripped  = "stripped (unprintable name)"
	notCarriedMoreStripped         = "more stripped capabilities"
)

// notCarriedIdentifier matches an identifier safe to print. Anything else
// is replaced with a fixed label. The pattern is ASCII on purpose so a
// server-controlled string reaches a status surface only when it is short
// and limited to those characters.
var notCarriedIdentifier = regexp.MustCompile(`^[A-Za-z0-9._/-]{1,128}$`)

// notCarriedRule is one fixed row. The extension and stripped ids are
// markers: a server can have several, so the evaluator expands them
// instead of emitting the marker row.
type notCarriedRule struct {
	id      string
	label   string
	basis   string
	applies func(NotCarriedInput) bool
}

// notCarriedTable is maintained by hand. Every change to what the gateway
// relays must update it. It lists known gaps and is not proven complete.
// tests/integration/differential_test.go checks declared rewrites and
// recorded gaps for the cases it runs over HTTP. That suite is not a
// completeness proof for this table.
//
// An empty result is not a claim that the server loses nothing. Resource
// list-changed is not a row: the gateway advertises it on the stateless
// generation. The UI extension is not a row: the gateway has a carry path
// for it, and this table does not claim that path carried or dropped it.
var notCarriedTable = []notCarriedRule{
	{
		id: "skills", label: "skills (declared, not relayed)", basis: notCarriedBasisDeclared,
		applies: func(in NotCarriedInput) bool {
			_, ok := in.Capabilities.Extensions[SkillsExtensionID]
			return ok
		},
	},
	{
		id: "instructions", label: "instructions (declared, not relayed)", basis: notCarriedBasisDeclared,
		applies: func(in NotCarriedInput) bool { return in.Instructions },
	},
	{
		id: "resources_subscribe", label: "resource subscriptions (declared, not relayed)", basis: notCarriedBasisDeclared,
		applies: func(in NotCarriedInput) bool {
			return in.Capabilities.Resources != nil && in.Capabilities.Resources.Subscribe
		},
	},
	{
		id: "tasks", label: tasksNotCarriedLabel, basis: notCarriedBasisDeclared,
		applies: func(in NotCarriedInput) bool {
			if strippedNamesTasks(in.Stripped) {
				return false
			}
			_, ok := in.Capabilities.Extensions[TasksExtensionID]
			return ok
		},
	},
	// extension is a marker. The evaluator expands it into one row per
	// unknown extension, sorted by identifier, instead of emitting this row.
	{id: "extension"},
	{
		id: "server_requests", label: "server-initiated requests (elicitation, sampling, roots)", basis: notCarriedBasisGeneration,
		applies: func(in NotCarriedInput) bool { return in.Generation == string(EraHandshake) },
	},
	{
		id: "progress", label: "progress notifications (token withheld, notifications not relayed)", basis: notCarriedBasisProtocol,
		applies: func(in NotCarriedInput) bool {
			return in.Generation == string(EraHandshake) || in.Generation == string(EraStateless)
		},
	},
	// stripped is a marker. The evaluator appends one row per withheld
	// client capability instead of emitting this row.
	{id: "stripped"},
}

// NotCarriedItem is one known protocol feature a server does not get
// through the gateway. Extension is set only on an extension entry whose
// identifier matched notCarriedIdentifier.
type NotCarriedItem struct {
	ID        string `json:"id"`
	Label     string `json:"label"`
	Basis     string `json:"basis"`
	Extension string `json:"extension,omitempty"`
}

// NotCarriedInput is the recorded downstream declaration the evaluation
// reads. It takes no I/O. An empty Generation, or SpeaksMCP false, returns
// no entries. That empty result is not a completeness claim.
type NotCarriedInput struct {
	Generation   string
	SpeaksMCP    bool
	Capabilities Capabilities
	Instructions bool
	// Stripped is the client capabilities withheld from this server.
	// Nil when none were recorded.
	Stripped []string
}

// notCarriedEntries returns the known gaps for one server, in table order,
// then stripped entries. It does not call downstream and does not retain
// instruction text.
func notCarriedEntries(in NotCarriedInput) []NotCarriedItem {
	if in.Generation == "" || !in.SpeaksMCP {
		return nil
	}
	var items []NotCarriedItem
	for _, rule := range notCarriedTable {
		switch rule.id {
		case "extension":
			items = append(items, notCarriedExtensions(in.Capabilities.Extensions)...)
			continue
		case "stripped":
			items = append(items, notCarriedStripped(in.Stripped)...)
			continue
		}
		if rule.applies != nil && rule.applies(in) {
			items = append(items, NotCarriedItem{ID: rule.id, Label: rule.label, Basis: rule.basis})
		}
	}
	if len(items) == 0 {
		return nil
	}
	return items
}

// notCarriedFor reads only what the client already recorded. A nil client,
// or a client with an empty generation, returns no entries. OpenAPI
// clients report an empty generation, so they take this path and no other.
func notCarriedFor(client AgentClient, stripped []string) []NotCarriedItem {
	if client == nil {
		return nil
	}
	generation := protocolGenerationOf(client)
	in := NotCarriedInput{
		Generation: generation,
		SpeaksMCP:  generation != "",
		Stripped:   stripped,
	}
	if src, ok := client.(interface{ DownstreamCapabilities() Capabilities }); ok {
		in.Capabilities = src.DownstreamCapabilities()
	}
	if src, ok := client.(interface{ DownstreamInstructions() bool }); ok {
		in.Instructions = src.DownstreamInstructions()
	}
	return notCarriedEntries(in)
}

func notCarriedExtensions(ext map[string]json.RawMessage) []NotCarriedItem {
	if len(ext) == 0 {
		return nil
	}
	ids := make([]string, 0, len(ext))
	for id := range ext {
		switch id {
		case TasksExtensionID, SkillsExtensionID, UIExtensionID:
			continue
		}
		ids = append(ids, id)
	}
	sort.Strings(ids)
	if len(ids) == 0 {
		return nil
	}
	shown := ids
	overflow := 0
	if len(ids) > maxNotCarriedExtensions {
		shown = ids[:maxNotCarriedExtensions]
		overflow = len(ids) - maxNotCarriedExtensions
	}
	items := make([]NotCarriedItem, 0, len(shown)+1)
	for _, id := range shown {
		item := NotCarriedItem{ID: "extension", Basis: notCarriedBasisDeclared}
		if notCarriedIdentifier.MatchString(id) {
			item.Label = "extension " + id + " (declared, not relayed)"
			item.Extension = id
		} else {
			item.Label = notCarriedUnprintableExtension
		}
		items = append(items, item)
	}
	if overflow > 0 {
		items = append(items, NotCarriedItem{
			ID:    "extension",
			Label: strconv.Itoa(overflow) + " more extensions",
			Basis: notCarriedBasisDeclared,
		})
	}
	return items
}

func notCarriedStripped(names []string) []NotCarriedItem {
	if len(names) == 0 {
		return nil
	}
	items := make([]NotCarriedItem, 0, len(names))
	for _, name := range names {
		items = append(items, NotCarriedItem{
			ID:    "stripped",
			Label: strippedLabel(name),
			Basis: notCarriedBasisStripped,
		})
	}
	return items
}

// strippedLabel prints name only when it matches the identifier pattern.
// Gateway sentinels from the strip store are not identifiers, and they
// are not printed either: (more) becomes a fixed overflow label, and
// every other non-matching name becomes the unprintable label.
func strippedLabel(name string) string {
	if notCarriedIdentifier.MatchString(name) {
		return name + " (stripped)"
	}
	if name == moreStripName {
		return notCarriedMoreStripped
	}
	return notCarriedUnprintableStripped
}

func strippedNamesTasks(names []string) bool {
	needle := "extensions/" + TasksExtensionID
	for _, name := range names {
		if name == TasksExtensionID || name == needle {
			return true
		}
	}
	return false
}
