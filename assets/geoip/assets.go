// Package geoassets embeds the licensed offline databases and country names.
package geoassets

import "embed"

//go:embed ip2region_v4.xdb.gz ip2region_v6.xdb.gz countries_zh.json
var Files embed.FS
