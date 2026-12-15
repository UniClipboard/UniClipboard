package content

import "github.com/uniclipboard/unic/engine/api"

func CloneDescriptor(d api.ContentDescriptor) api.ContentDescriptor {
	d.SourceApplication = d.SourceApplication.Clone()
	d.Parts = append([]api.PartDescriptor{}, d.Parts...)
	return d
}
