package desktopui

import (
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/marketplace"
	"github.com/uniclipboard/unic/internal/localdata"
)

func (d *viewState) decodePluginImage(data []byte) ui.ImageSource {
	if len(data) == 0 {
		return nil
	}
	cache := d.pluginImages
	if image, ok := cache[string(data)]; ok {
		return image
	}
	if cache == nil || len(cache) >= 256 {
		cache = make(map[string]ui.ImageSource)
		d.pluginImages = cache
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

func (d *viewState) installedPluginCatalog(item localdata.PluginInfo) (localdata.MarketplaceEntry, bool) {
	return d.marketplaceEntry(pluginImplementationID(item))
}

func (d *viewState) installedPluginImage(item localdata.PluginInfo, catalog localdata.MarketplaceEntry) ui.ImageSource {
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

func (d *viewState) marketplacePluginImage(entry localdata.MarketplaceEntry) ui.ImageSource {
	if item, ok := d.installedExternalPlugin(entry.ID); ok {
		return d.installedPluginImage(item, entry)
	}
	return d.decodePluginImage(entry.IconPNG)
}

func (d *viewState) pluginForSyncInstance(id string) (localdata.PluginInfo, localdata.MarketplaceEntry, bool) {
	if id == "" {
		return localdata.PluginInfo{}, localdata.MarketplaceEntry{}, false
	}
	if item, ok := d.installedExternalPlugin(id); ok {
		entry, _ := d.installedPluginCatalog(item)
		return item, entry, true
	}
	if channel := d.live.Devices.Pairing.Channel(id); channel != nil && channel.ImplementationID != "" {
		id = channel.ImplementationID
		if item, ok := d.installedExternalPlugin(id); ok {
			entry, _ := d.installedPluginCatalog(item)
			return item, entry, true
		}
	}
	entry, _ := d.marketplaceEntry(id)
	return localdata.PluginInfo{}, entry, false
}

func (d *viewState) syncPluginImage(instanceID string) ui.ImageSource {
	item, catalog, installed := d.pluginForSyncInstance(instanceID)
	if installed {
		return d.installedPluginImage(item, catalog)
	}
	return d.decodePluginImage(catalog.IconPNG)
}

func (d *viewState) syncPluginName(instanceID string) string {
	item, catalog, installed := d.pluginForSyncInstance(instanceID)
	if installed {
		name, _ := d.pluginDisplay(item)
		return name
	}
	return catalog.Name
}
