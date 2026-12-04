// Package geoassets shares the existing licensed offline data between release
// hosts during migration. No Rust code or runtime is needed by the Go host.
package geoassets

import "embed"

//go:embed ip2region_v4.xdb.gz ip2region_v6.xdb.gz countries_zh.json
var Files embed.FS
