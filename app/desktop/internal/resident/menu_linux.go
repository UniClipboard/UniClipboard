package resident

import (
	"strings"
	"sync"

	"github.com/godbus/dbus/v5"
)

// com.canonical.dbusmenu serves a flat tree. Never reuse the previous
// snapshot's IDs: a pending-request row can appear above a pressed item.
type dbusMenu struct {
	mu       sync.RWMutex
	revision uint32
	base     int32
	items    Menu
}

type entry struct {
	ID    int32
	Props map[string]dbus.Variant
}

type layout struct {
	ID       int32
	Props    map[string]dbus.Variant
	Children []dbus.Variant
}

type menuEvent struct {
	ID        int32
	Name      string
	Data      dbus.Variant
	Timestamp uint32
}

func (m *dbusMenu) replace(items Menu) uint32 {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.base += int32(len(m.items))
	m.revision++
	m.items = items
	return m.revision
}

func (m *dbusMenu) item(id int32) (entry, bool) {
	e := entry{id, make(map[string]dbus.Variant)}
	if id == 0 {
		e.Props["children-display"] = dbus.MakeVariant("submenu")
		return e, true
	}
	i := int(id - m.base - 1)
	if i < 0 || i >= len(m.items) {
		return e, false
	}
	it := m.items[i]
	if it.Click == nil {
		e.Props["type"] = dbus.MakeVariant("separator")
	} else {
		e.Props["label"] = dbus.MakeVariant(strings.ReplaceAll(it.Label, "_", "__"))
	}
	return e, true
}

func (m *dbusMenu) GetLayout(parent, depth int32, _ []string) (uint32, layout, *dbus.Error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	e, ok := m.item(parent)
	if !ok {
		return 0, layout{}, &dbus.ErrMsgInvalidArg
	}
	out := layout{ID: e.ID, Props: e.Props}
	if parent == 0 && depth != 0 {
		for i := range m.items {
			child, _ := m.item(m.base + int32(i) + 1)
			out.Children = append(out.Children, dbus.MakeVariant(layout{ID: child.ID, Props: child.Props}))
		}
	}
	return m.revision, out, nil
}

func (m *dbusMenu) GetGroupProperties(ids []int32, _ []string) ([]entry, *dbus.Error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if len(ids) == 0 {
		ids = append(ids, 0)
		for i := range m.items {
			ids = append(ids, m.base+int32(i)+1)
		}
	}
	var out []entry
	for _, id := range ids {
		if e, ok := m.item(id); ok {
			out = append(out, e)
		}
	}
	return out, nil
}

func (m *dbusMenu) GetProperty(id int32, key string) (dbus.Variant, *dbus.Error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	e, _ := m.item(id)
	v, ok := e.Props[key]
	if !ok {
		return dbus.Variant{}, &dbus.ErrMsgInvalidArg
	}
	return v, nil
}
func (m *dbusMenu) Event(id int32, name string, _ dbus.Variant, _ uint32) *dbus.Error {
	if name == "clicked" {
		Post(func() {
			m.mu.RLock()
			items, i := m.items, int(id-m.base-1)
			m.mu.RUnlock()
			items.selectItem(i)
		})
	}
	return nil
}
func (m *dbusMenu) EventGroup(events []menuEvent) ([]int32, *dbus.Error) {
	for _, e := range events {
		_ = m.Event(e.ID, e.Name, e.Data, e.Timestamp)
	}
	return nil, nil
}
func (*dbusMenu) AboutToShow(int32) (bool, *dbus.Error)                    { return false, nil }
func (*dbusMenu) AboutToShowGroup([]int32) ([]int32, []int32, *dbus.Error) { return nil, nil, nil }
