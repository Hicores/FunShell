package remotefiles

import (
	"context"
	"errors"
	"path"
	"strings"
)

const dependencies = `if ! command -v tar >/dev/null 2>&1; then printf '%s\n' '服务器缺少 tar 命令' >&2; exit 127; fi; if ! command -v gzip >/dev/null 2>&1; then printf '%s\n' '服务器缺少 gzip 命令' >&2; exit 127; fi; `

func (s Service) CreateArchive(ctx context.Context, id, source, archive string) (string, error) {
	if err := mutablePath(source); err != nil {
		return "", err
	}
	if err := mutablePath(archive); err != nil {
		return "", err
	}
	source, archive = path.Clean(source), path.Clean(archive)
	if !strings.HasSuffix(strings.ToLower(archive), ".tar.gz") {
		return "", errors.New("压缩包名称必须以 .tar.gz 结尾")
	}
	if path.Dir(source) != path.Dir(archive) || source == archive {
		return "", errors.New("压缩包需要以不同名称保存在打包对象所在目录")
	}
	command := dependencies + "if [ ! -e " + Quote(source) + " ] && [ ! -L " + Quote(source) + " ]; then printf '%s\\n' '打包对象不存在' >&2; exit 2; fi; if [ -e " + Quote(archive) + " ] || [ -L " + Quote(archive) + " ]; then printf '%s\\n' '当前目录已经存在同名压缩包' >&2; exit 17; fi; tar -czf " + Quote(archive) + " -C " + Quote(path.Dir(source)) + " " + Quote("./"+path.Base(source))
	return archive, s.command(ctx, id, "打包", command)
}
func (s Service) ExtractArchive(ctx context.Context, id, archive, destination string) (string, error) {
	if err := ValidatePath(archive); err != nil {
		return "", err
	}
	if err := ValidatePath(destination); err != nil {
		return "", err
	}
	if !strings.HasSuffix(strings.ToLower(archive), ".tar.gz") {
		return "", errors.New("压缩包名称必须以 .tar.gz 结尾")
	}
	command := dependencies + "tar -tzf " + Quote(archive) + " >/dev/null && mkdir -p -- " + Quote(destination) + " && tar -xzf " + Quote(archive) + " -C " + Quote(destination)
	return destination, s.command(ctx, id, "解包", command)
}
