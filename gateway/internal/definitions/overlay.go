package definitions

// Autopilot's own profile sections (glidepath, airframe), layered on the schema the pinned Clearance release publishes.
//
// Since Clearance v0.72.0 agent-definition.schema.json is Clearance's: it names only the sections Clearance reads and passes any other
// object through unread. Autopilot checks its own sections with a stricter schema of its own, as Clearance's notes ask a platform to:
// agent-definition.overlay.json adds them and closes the profile again. That file is the one place they are written. This package embeds
// it, the Python reference reads it through a link (src/autopilot/engine/schemas/agent-definition.overlay.json, engine/profile.py
// with_overlay), and the generators read the layered schema from Python.

import (
	_ "embed"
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
}
