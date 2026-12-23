package plugins

import (
	"bytes"
	"context"
	"encoding/json"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	api "github.com/uniclipboard/unic/internal/localapi"
	"github.com/uniclipboard/unic/plugin/settings"
)

// Form keeps a single instance draft and its independent service revision.
// Write-only replacements live only in the draft and in an admitted request.
type Form struct {
	id, revision          string
	schema                settings.Schema
	values                map[string]any
	saved                 []byte
	secrets, touched      map[string]bool
	restart, valid, dirty bool
	version, generation   uint64
}

func NewForm(id string) *Form         { return &Form{id: id} }
func (f *Form) Generation() uint64    { return f.generation }
func (f *Form) Ready() bool           { return f.generation != 0 }
func (f *Form) Valid() bool           { return f.valid }
func (f *Form) Dirty() bool           { return f.dirty }
func (f *Form) ShowInvalid() bool     { return !f.valid && (f.dirty || len(f.touched) != 0) }
func (f *Form) RestartRequired() bool { return f.restart }

func (f *Form) Load(state api.PluginSettings) error {
	if _, err := settings.Parse(state.Schema); err != nil {
		return err
	}
	var schema settings.Schema
	if err := json.Unmarshal(state.Schema, &schema); err != nil {
		return err
	}
	values, err := settings.DecodeValues(state.Values)
	if err != nil {
		return err
	}
	saved, err := json.Marshal(values)
	if err != nil {
		return err
	}
	f.schema, f.values, f.saved = schema, values, saved
	f.revision, f.secrets, f.restart = state.Revision, state.Secrets, state.Restart
	f.touched = map[string]bool{}
	f.generation++
	f.version++
	f.valid, f.dirty = f.validObject(&f.schema, f.values, ""), false
	return nil
}

func (f *Form) edited() {
	f.version++
	f.valid = f.validObject(&f.schema, f.values, "")
	raw, err := json.Marshal(f.values)
	f.dirty = err != nil || !bytes.Equal(raw, f.saved)
}

type FormResult uint8

const (
	FormOK FormResult = iota
	FormInvalid
	FormTooLarge
	FormConflict
	FormFailed
)

func (s *Session) stopFormRead() {
	if s.formRead != nil {
		s.formRead()
		s.formRead = nil
		s.readingForm = nil
		s.FormReadSince = time.Time{}
	}
}

// ReadForm follows the selected instance. It never occupies the window's
// mutation queue or prevents history from refreshing.
func (s *Session) ReadForm(parent context.Context, client *api.Client, post func(func()), f *Form, done func(FormResult)) {
	if s.instance != f.id || s.readingForm == f || parent.Err() != nil {
		return
	}
	s.stopFormRead()
	read, stop := context.WithCancel(parent)
	s.readingForm = f
	s.formRead, s.FormReadSince = stop, time.Now()
	f.version++
	id, version := f.id, f.version
	go func() {
		ctx, cancel := context.WithTimeout(read, 15*time.Second)
		state, err := client.PluginSettings(ctx, id)
		cancel()
		post(func() {
			if read.Err() != nil {
				return
			}
			s.stopFormRead()
			done(f.accept(version, state, err))
		})
	}()
}

// BeginSave captures the revision and values before the worker takes over.
func (f *Form) BeginSave(client *api.Client) (func(context.Context) func() FormResult, FormResult) {
	if !f.valid {
		return nil, FormInvalid
	}
	raw, err := json.Marshal(f.values)
	if err != nil || len(raw) > settings.MaxConfigBytes {
		return nil, FormTooLarge
	}
	edit := api.PluginSettingsEdit{Revision: f.revision, Values: raw}
	f.version++
	id, version := f.id, f.version
	return func(ctx context.Context) func() FormResult {
		state, err := client.SavePluginSettings(ctx, id, edit)
		return func() FormResult { return f.accept(version, state, err) }
	}, FormOK
}

func (f *Form) accept(version uint64, state api.PluginSettings, err error) FormResult {
	if f.version != version || err == nil && f.Load(state) == nil {
		return FormOK
	}
	if api.ReasonOf(err) == "conflict" {
		return FormConflict
	}
	return FormFailed
}

// Object and Property refer to one generation of the form. A missing nested
// object is attached only when the first field inside it changes.
type Object struct {
	Schema     *settings.Schema
	form       *Form
	parent     *Property
	values     map[string]any
	generation uint64
}

func (f *Form) Root() Object {
	return Object{Schema: &f.schema, form: f, values: f.values, generation: f.generation}
}

type Property struct {
	Schema   *settings.Schema
	Required bool
	Path     string
	owner    Object
	key      string
}

func (o Object) Property(key string) Property {
	var parent string
	if o.parent != nil {
		parent = o.parent.Path
	}
	return Property{Schema: o.Schema.Properties[key], Required: slices.Contains(o.Schema.Required, key), Path: fieldPath(parent, key), owner: o, key: key}
}

func (p Property) HasSecret() bool    { return p.owner.form.secrets[p.Path] }
func (p Property) Value() (any, bool) { value, ok := p.owner.values[p.key]; return value, ok }
func (p Property) EffectiveValue() any {
	if value, ok := p.Value(); ok {
		return value
	}
	return InitialValue(p.Schema)
}

func (p Property) Object(value any) Object {
	child, _ := value.(map[string]any)
	if child == nil {
		child = map[string]any{}
	}
	return Object{Schema: p.Schema, form: p.owner.form, values: child, parent: &p, generation: p.owner.generation}
}

func (p Property) Set(value any) {
	f := p.owner.form
	if p.owner.generation != f.generation {
		return
	}
	p.owner.values[p.key] = value
	for o := p.owner; o.parent != nil; o = o.parent.owner {
		o.parent.owner.values[o.parent.key] = o.values
	}
	f.touched[p.Path] = true
	f.edited()
}

func (p Property) Unset() {
	f := p.owner.form
	if p.owner.generation != f.generation || p.Required {
		return
	}
	delete(p.owner.values, p.key)
	delete(f.touched, p.Path)
	f.edited()
}

// Items is borrowed for rendering. Every edit updates validity and the
// request version through Set, including collection changes.
func (p Property) Items() []any {
	items, _ := p.EffectiveValue().([]any)
	return items
}

func (p Property) CanAppend(length int) bool {
	return p.Schema.MaxItems == nil || length < *p.Schema.MaxItems
}

func (p Property) AppendItem() {
	items := p.Items()
	if p.CanAppend(len(items)) {
		p.Set(append(items, InitialValue(p.Schema.Items)))
	}
}

func (p Property) SetItem(index int, value any) {
	items := p.Items()
	if index >= 0 && index < len(items) && p.owner.generation == p.owner.form.generation {
		items[index] = value
		p.Set(items)
	}
}

func (p Property) RemoveItem(index int) {
	items := p.Items()
	if index >= 0 && index < len(items) && p.owner.generation == p.owner.form.generation {
		p.Set(slices.Delete(items, index, index+1))
	}
}

func StepNumber(field *settings.Schema, text string, delta float64) (string, bool) {
	minimum, maximum := -float64(settings.MaxSafeNumber), float64(settings.MaxSafeNumber)
	if field.Minimum != nil {
		minimum = *field.Minimum
	}
	if field.Maximum != nil {
		maximum = *field.Maximum
	}
	number, err := strconv.ParseFloat(text, 64)
	next := number + delta
	if err != nil || ValidateField(field, json.Number(text)) != nil || next < minimum || next > maximum {
		return "", false
	}
	if field.Type == "integer" {
		return strconv.FormatInt(int64(math.Round(next)), 10), true
	}
	return strconv.FormatFloat(next, 'f', -1, 64), true
}

func DecodeOption(raw string) (any, bool) {
	values, err := settings.DecodeValues([]byte(`{"value":` + raw + "}"))
	return values["value"], err == nil
}

func fieldPath(parent, key string) string {
	return parent + "/" + strings.ReplaceAll(strings.ReplaceAll(key, "~", "~0"), "/", "~1")
}

// validObject checks the draft, treating an omitted write-only value as the
// saved secret when the service reports one at that path.
func (f *Form) validObject(schema *settings.Schema, values map[string]any, parent string) bool {
	for key, field := range schema.Properties {
		value, present := values[key]
		required := slices.Contains(schema.Required, key)
		path := fieldPath(parent, key)
		if field.WriteOnly {
			if !present && (f.secrets[path] || !required) || present && value == nil && !required {
				continue
			}
			if ValidateField(field, value) != nil {
				return false
			}
			continue
		}
		if !present {
			if !required {
				continue
			}
			if len(field.Default) == 0 {
				return false
			}
			value = InitialValue(field)
		}
		if field.Type == "object" {
			nested, ok := value.(map[string]any)
			if !ok || !f.validObject(field, nested, path) {
				return false
			}
			continue
		}
		if ValidateField(field, value) != nil {
			return false
		}
	}
	return true
}

func InitialValue(field *settings.Schema) any {
	raw := field.Default
	if len(raw) == 0 && len(field.Enum) != 0 {
		raw = field.Enum[0]
	}
	if len(raw) != 0 {
		if value, ok := DecodeOption(string(raw)); ok {
			return value
		}
	}
	switch field.Type {
	case "object":
		return map[string]any{}
	case "array":
		return []any{}
	case "boolean":
		return false
	case "integer", "number":
		return json.Number("0")
	}
	return ""
}

func ValidateField(field *settings.Schema, value any) error {
	if number, ok := value.(json.Number); ok && number == "" {
		return &settings.Error{Code: "type"}
	}
	return settings.ValidateField(field, value)
}
