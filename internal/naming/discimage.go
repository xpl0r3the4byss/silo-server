package naming

import (
	"path"
	"strings"
)

// outsideDiscImage returns the slash-separated path of a disc image's main
// title, X.iso/X.mpg, as if the title were an ordinary file in the image's
// place. The image is the movie's file and not a folder that names it.
func outsideDiscImage(filePath string) string {
	image, name := path.Split(filePath)
	image = strings.TrimSuffix(image, "/")
	ext := path.Ext(image)
	if !strings.EqualFold(ext, ".iso") || path.Base(strings.TrimSuffix(image, ext)) != strings.TrimSuffix(name, path.Ext(name)) {
		return filePath
	}
	return path.Join(path.Dir(image), name)
}
