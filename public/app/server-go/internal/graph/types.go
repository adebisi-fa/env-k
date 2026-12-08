package graph

import "github.com/envkey/envkey/public/app/server-go/internal/db"

// ByType groups graph objects by their pluralized type (type + "s" — every graph
// type pluralizes regularly), mirroring core graphTypes. Downstream permitted-graph
// logic indexes by these keys. Ordering within a group is not preserved here: the
// permitted view is compared as a set (order-insensitive JSON, design Decision #2),
// so the cosmetic name/orderIndex sorts the TS applies are omitted until the
// response-serialization layer needs them.
type ByType map[string][]*db.Object

// GraphTypes groups the graph's objects by pluralized type.
func GraphTypes(g map[string]*db.Object) ByType {
	byType := ByType{}
	for _, o := range g {
		t, _ := o.Body["type"].(string)
		if t == "" {
			continue
		}
		byType[t+"s"] = append(byType[t+"s"], o)
	}
	return byType
}

// ActiveGraph drops soft-deleted objects (getActiveGraph).
func ActiveGraph(g map[string]*db.Object) map[string]*db.Object {
	out := make(map[string]*db.Object, len(g))
	for id, o := range g {
		if o.DeletedAt == nil || *o.DeletedAt == 0 {
			out[id] = o
		}
	}
	return out
}

// Org returns the single org object (grouped.orgs[0]).
func (b ByType) Org() *db.Object {
	if o := b["orgs"]; len(o) > 0 {
		return o[0]
	}
	return nil
}

// IDs returns the ids of a type group (helper for permitted-set comparisons).
func (b ByType) IDs(pluralType string) []string {
	var ids []string
	for _, o := range b[pluralType] {
		if id, ok := o.Body["id"].(string); ok {
			ids = append(ids, id)
		}
	}
	return ids
}
