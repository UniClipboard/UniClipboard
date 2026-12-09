package plugin

// Built-in tag IDs are language-independent. Hosts translate only their labels.
const (
	TagText      = "builtin:text"
	TagImage     = "builtin:image"
	TagFiles     = "builtin:files"
	TagFolder    = "builtin:folder"
	TagLink      = "builtin:link"
	TagAppLink   = "builtin:app_link"
	TagEmail     = "builtin:email"
	TagCode      = "builtin:code"
	TagColor     = "builtin:color"
	TagVersion   = "builtin:version"
	TagUUID      = "builtin:uuid"
	TagIPv4      = "builtin:ipv4"
	TagIPv6      = "builtin:ipv6"
	TagJSON      = "builtin:json"
	TagTableText = "builtin:table_text"
	TagDate      = "builtin:date"
	TagPath      = "builtin:path"
)

// TagFavorite marks a locally saved favorite and is omitted from tag catalogues.
const TagFavorite = "favorite"
