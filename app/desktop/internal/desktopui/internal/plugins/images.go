package plugins

import (
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/marketplace"
	"github.com/uniclipboard/unic/internal/localdata"
)

func (d *Page) decodePluginImage(data []byte) ui.ImageSource {
	if len(data) == 0 {
		return nil
	}
	cache := d.images
	if image, ok := cache[string(data)]; ok {
		return image
	}
	if cache == nil || len(cache) >= 256 {
		cache = make(map[string]ui.ImageSource)
		d.images = cache
	}
	bitmap, err := ui.DecodeBitmap(data)
	if err != nil {
		cache[string(data)] = nil
		return nil
	}
	cache[string(data)] = bitmap
	return bitmap
}

func pluginImplementationID(item localdata.PluginInfo) string {
	return marketplace.Implementation(item)
}

func (d *Page) installedPluginCatalog(item localdata.PluginInfo) (localdata.MarketplaceEntry, bool) {
	return d.marketplaceEntry(pluginImplementationID(item))
}

func (d *Page) installedPluginImage(item localdata.PluginInfo, catalog localdata.MarketplaceEntry) ui.ImageSource {
	if image := d.decodePluginImage(item.IconPNG); image != nil {
		return image
	}
	if isPluginGlyph(item.Icon) {
		return nil
	}
	if catalog.ID == "" {
		catalog, _ = d.installedPluginCatalog(item)
	}
	return d.decodePluginImage(catalog.IconPNG)
}

func (d *Page) marketplacePluginImage(entry localdata.MarketplaceEntry) ui.ImageSource {
	if item, ok := d.market.Find(entry.ID); ok {
		return d.installedPluginImage(item, entry)
	}
	return d.decodePluginImage(entry.IconPNG)
}

func (d *Page) pluginForSyncInstance(id string) (localdata.PluginInfo, localdata.MarketplaceEntry, bool) {
	if id == "" {
		return localdata.PluginInfo{}, localdata.MarketplaceEntry{}, false
	}
	if item, ok := d.market.Find(id); ok {
		entry, _ := d.installedPluginCatalog(item)
		return item, entry, true
	}
	if channel := d.host.Channel(id); channel != nil && channel.ImplementationID != "" {
		id = channel.ImplementationID
		if item, ok := d.market.Find(id); ok {
			entry, _ := d.installedPluginCatalog(item)
			return item, entry, true
		}
	}
	entry, _ := d.marketplaceEntry(id)
	return localdata.PluginInfo{}, entry, false
}

func (d *Page) SyncImage(instanceID string) ui.ImageSource {
	item, catalog, installed := d.pluginForSyncInstance(instanceID)
	if installed {
		return d.installedPluginImage(item, catalog)
	}
	return d.decodePluginImage(catalog.IconPNG)
}

func (d *Page) SyncName(instanceID string) string {
	item, catalog, installed := d.pluginForSyncInstance(instanceID)
	if installed {
		name, _ := d.pluginDisplay(item)
		return name
	}
	return catalog.Name
}
