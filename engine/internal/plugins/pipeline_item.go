package plugins

import (
	"slices"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/api/directory"
	"github.com/uniclipboard/unic/engine/internal/content"
	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/plugin"
	"github.com/uniclipboard/unic/sourceapp"
)

const (
	PipelineCaptured = plugin.EventCaptured
	PipelineReceived = plugin.EventReceived
)

// PipelineOrigin identifies where a pipeline item originated.
type PipelineOrigin struct {
	Kind     string
	DeviceID api.DeviceID
	PluginID string // set when Kind is "action"
}

// PipelineItem is the content-derived view exposed to processors and enrichers.
type PipelineItem struct {
	SourceApplication *sourceapp.Application
	ID                string
	Type              string
	Text              string
	Formats           []string
	Files             []plugin.File
	Origin            PipelineOrigin
}

// PluginItem converts a PipelineItem to the plugin SDK's immutable Item view.
func PluginItem(i PipelineItem, originalImages bool) plugin.Item {
	formats := slices.Clone(i.Formats)
	if !originalImages {
		formats = slices.DeleteFunc(formats, clip.IsOriginalImage)
	}
	out := plugin.Item{
		SourceApplication: i.SourceApplication.Clone(), ID: i.ID, Type: i.Type, Text: i.Text, Formats: formats,
		Origin: plugin.Origin{Kind: i.Origin.Kind, DeviceID: string(i.Origin.DeviceID), PluginID: i.Origin.PluginID},
	}
	out.Files = slices.Clone(i.Files)
	return out
}

// DescribePipelineItem builds a PipelineItem from a stored Content object.
func DescribePipelineItem(id string, c *content.Object, origin PipelineOrigin) PipelineItem {
	i := PipelineItem{SourceApplication: c.Source.Clone(), ID: id, Type: "text", Origin: origin}
	var hasImage, hasDirectory bool
	for _, p := range c.Parts {
		hasDirectory = hasDirectory || p.Desc.MIME == directory.MIME
		if p.Desc.Kind == api.PartFile {
			i.Files = append(i.Files, plugin.File{Name: p.Desc.Name, Size: p.Desc.Size})
			continue
		}
		i.Formats = append(i.Formats, p.Desc.MIME)
		hasImage = hasImage || content.IsImageRepresentation(p.Desc.MIME)
		if p.Desc.MIME == content.MimeText {
			i.Text = p.Text()
		}
	}
	switch {
	case content.DirectoryReference(c):
		i.Type = "directory_reference"
	case hasDirectory:
		i.Type = "directory"
	case len(i.Files) != 0:
		i.Type = "files"
	case hasImage:
		i.Type = "image"
	}
	return i
}
