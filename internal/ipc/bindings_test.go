package ipc

import (
	"fmt"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/tinwritescode/ugrammar/internal/diff"
	"github.com/tinwritescode/ugrammar/internal/i18n"
	"github.com/tinwritescode/ugrammar/internal/settings"
)

const bindings = "../../src/shared/bindings.ts"

// enums lists the values of every string type that crosses to the UI.
var enums = map[reflect.Type][]string{
	reflect.TypeFor[diff.Kind]():         names(diff.Kinds),
	reflect.TypeFor[i18n.Lang]():         names(i18n.Langs),
	reflect.TypeFor[settings.Tone]():     names(settings.Tones),
	reflect.TypeFor[settings.Mod]():      names(settings.Mods),
	reflect.TypeFor[settings.Provider](): names(settings.Providers),
	reflect.TypeFor[PopoverKind]():       names([]PopoverKind{Diff, Message, Loading, Note}),
	reflect.TypeFor[Choice]():            names([]Choice{Accept, Dismiss, Later}),
	reflect.TypeFor[StatusKind]():        names([]StatusKind{Idle, Checking, Paused, Failed, NeedsPermission}),
	reflect.TypeFor[PermissionID]():      names([]PermissionID{Accessibility}),
	reflect.TypeFor[UpdateNote]():        names([]UpdateNote{UpdateChecking, UpdateDownloading, UpToDate, UpdateFailed, UpdateUnsupported}),
}

// renamed keeps the names the UI already uses.
var renamed = map[reflect.Type]string{
	reflect.TypeFor[diff.Kind]():    "DiffKind",
	reflect.TypeFor[diff.Op]():      "DiffOp",
	reflect.TypeFor[PermissionID](): "PermissionId",
}

func names[T ~string](v []T) []string {
	var out []string
	for _, x := range v {
		out = append(out, string(x))
	}
	return out
}

type generator struct {
	t     *testing.T
	types map[string]string
}

// ref is t as TypeScript, declaring the types it needs on the way.
func (g *generator) ref(t reflect.Type) string {
	if t == reflect.TypeFor[settings.Language]() {
		t = reflect.TypeFor[i18n.Lang]()
	}
	name := t.Name()
	if r, ok := renamed[t]; ok {
		name = r
	}
	switch t.Kind() {
	case reflect.Bool:
		return "boolean"
	case reflect.Int, reflect.Float64:
		return "number"
	case reflect.Slice:
		return "Array<" + g.ref(t.Elem()) + ">"
	case reflect.Map:
		elem := g.ref(t.Elem())
		if t.Elem() == reflect.TypeFor[settings.Tone]() {
			elem += " | null" // an app set to "errors only"
		}
		return "{ [key in " + g.ref(t.Key()) + "]: " + elem + " }"
	case reflect.String:
		if t == reflect.TypeFor[string]() {
			return "string"
		}
		values, ok := enums[t]
		if !ok {
			g.t.Fatalf("list the values of %v in enums", t)
		}
		g.types[name] = `"` + strings.Join(values, `" | "`) + `"`
		return name
	case reflect.Struct:
		if _, done := g.types[name]; done {
			return name
		}
		g.types[name] = "" // guards against cycles
		var b strings.Builder
		b.WriteString("{\n")
		for f := range t.Fields() {
			key, opts, _ := strings.Cut(f.Tag.Get("json"), ",")
			ts := g.ref(f.Type)
			if opts == "omitempty" {
				key += "?"
			}
			if f.Tag.Get("ts") == "nullable" {
				ts += " | null"
			}
			fmt.Fprintf(&b, "  %s: %s;\n", key, ts)
		}
		g.types[name] = b.String() + "}"
		return name
	}
	g.t.Fatalf("no TypeScript for %v", t)
	return ""
}

// The UI's copies of these types are generated from them. A stale copy is rewritten and fails this test
// once, so the change shows up in the diff.
func TestTypeScriptBindings(t *testing.T) {
	g := &generator{t, map[string]string{}}
	g.ref(reflect.TypeFor[TrayState]())
	g.ref(reflect.TypeFor[PopoverPayload]())
	g.ref(reflect.TypeFor[AppInfo]())
	g.ref(reflect.TypeFor[Choice]())
	g.ref(reflect.TypeFor[ConnectionStatus]())
	var b strings.Builder
	b.WriteString("// Generated from the Go types in internal/ipc by its TestTypeScriptBindings. Do not edit.\n")
	keys := []string{}
	for k := range g.types {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		fmt.Fprintf(&b, "\nexport type %s = %s;\n", k, g.types[k])
	}
	if old, err := os.ReadFile(bindings); err == nil && string(old) == b.String() {
		return
	}
	if err := os.WriteFile(bindings, []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Fatal("src/shared/bindings.ts was stale and is rewritten now; run the tests again")
}
