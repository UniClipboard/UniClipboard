package panel

import (
	"github.com/uniclipboard/unic/internal/localdata"
)

func QueueItem(kind Kind, lost bool, it localdata.HistoryItem) Item {
	_, plain := FindPlainTextPart(it)
	return Item{Kind: kind, Lost: lost, NoPlainText: len(it.Parts) > 0 && !plain}
}

func Content(it localdata.HistoryItem) Kind {
	switch it.Kind {
	case "text":
		for _, part := range it.Parts {
			if part.MIME == "text/html" {
				return RichText
			}
		}
		return Text
	case "image":
		return Image
	case "directory", "directory_reference":
		return Folder
	case "files":
		return File
	}
	return Kind(it.Kind)
}
