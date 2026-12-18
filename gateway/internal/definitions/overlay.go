package definitions

// Autopilot's own profile sections (glidepath, airframe) and its closed list of trigger types, layered on the schema the pinned Clearance
// release publishes.
//
// Since Clearance v0.72.0 agent-definition.schema.json is Clearance's: it names only the sections Clearance reads and passes any other
// object through unread. Autopilot checks its own sections with a stricter schema of its own, as Clearance's notes ask a platform to:
// agent-definition.overlay.json adds them and closes the profile again. That file is the one place they are written. This package embeds
// it, the Python reference reads it through a link (src/autopilot/engine/schemas/agent-definition.overlay.json, engine/profile.py
// with_overlay), and the generators read the layered schema from Python.

import (
	_ "embed"
	"fmt"
)

//go:embed agent-definition.overlay.json
var overlayJSON []byte

// withOverlay layers the overlay on the definition schema: each key of profile.properties is added after Clearance's sections (a section
// Clearance's schema already names panics, so that a person decides which one holds), and every other key of profile replaces Clearance's
// in place, as Python's dict assignment does.
func withOverlay(root *OMap) {
	v, err := DecodeJSON(overlayJSON)
	if err != nil {
		panic("the definition schema's overlay does not parse: " + err.Error())
	}
	over := v.(*OMap).M["profile"].(*OMap)
	profile := root.M["properties"].(*OMap).M["profile"].(*OMap)
	for _, k := range over.Keys {
		if k != "properties" {
			profile.Set(k, over.M[k])
			continue
		}
		sections := profile.M["properties"].(*OMap)
		add := over.M[k].(*OMap)
		for _, name := range add.Keys {
			if _, ok := sections.M[name]; ok {
				panic("the definition schema already names profile." + name + "; the overlay must not add it again")
			}
			sections.Set(name, add.M[name])
		}
	}
	withTriggerTypes(root, v.(*OMap).M["triggers"].(*OMap))
}

// triggerType is the trigger type a form names (its properties.type.const), or nil for a form that takes more than one type.
func triggerType(form any) any {
	f, _ := form.(*OMap)
	if f == nil {
		return nil
	}
	props, _ := f.M["properties"].(*OMap)
	if props == nil {
		return nil
	}
	typ, _ := props.M["type"].(*OMap)
	if typ == nil {
		return nil
	}
	return typ.M["const"]
}

// withTriggerTypes closes the trigger types, as Python's with_trigger_types does: the overlay's triggers.types is the one list of the
// types a definition may name. Of Clearance's trigger forms only those whose type is a const in the list are kept (the form Clearance
// v0.73.0 on adds for a type it does not know is dropped, so a misspelled type is refused), each of triggers.forms is added after them,
// and every type in the list must then have a form and every form a type in the list; anything else panics, so that a person decides.
func withTriggerTypes(root *OMap, triggers *OMap) {
	listed := map[any]bool{}
	var types []any
	for _, t := range triggers.M["types"].([]any) {
		if listed[t] {
			panic(fmt.Sprintf("the overlay's trigger types repeat one: %v", t))
		}
		listed[t] = true
		types = append(types, t)
	}
	items := root.M["properties"].(*OMap).M["triggers"].(*OMap).M["items"].(*OMap)
	var kept []any
	has := func(t any) bool {
		for _, f := range kept {
			if triggerType(f) == t {
				return true
			}
		}
		return false
	}
	for _, f := range items.M["oneOf"].([]any) {
		t := triggerType(f)
		if t == nil {
			continue
		}
		if !listed[t] {
			panic(fmt.Sprintf("the definition schema has a trigger type the overlay does not list: %v; name it there or leave it out", t))
		}
		kept = append(kept, f)
	}
	for _, f := range triggers.M["forms"].([]any) {
		t := triggerType(f)
		if !listed[t] {
			panic(fmt.Sprintf("the overlay adds a trigger form of a type it does not list: %v", t))
		}
		if has(t) {
			panic(fmt.Sprintf("the definition schema already has the trigger type %v; the overlay must not add it again", t))
		}
		kept = append(kept, f)
	}
	for _, t := range types {
		if !has(t) {
			panic(fmt.Sprintf("the overlay lists a trigger type that has no form: %v", t))
		}
	}
	items.Set("oneOf", kept)
}
