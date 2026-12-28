package fspath

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Silo-Server/silo-server/internal/discimage"
)

// A title of a DVD or Blu-ray image has a path inside the image, such as
// "Film (1999).iso/Film (1999).mpg" (internal/discimage). The functions here
// answer for such a path the way they answer for a file, and CommandContext
// points FFmpeg at the title's bytes in the image, so the code that stats,
// probes and plays a file works on a title without knowing.

// ErrDiscTitle is an *os.File open of a title in a disc image, which has no
// file of its own: read it through OpenReader.
var ErrDiscTitle = errors.New("fspath: a disc title has no file; use OpenReader")

// IsDiscTitle reports whether name is a path inside a disc image. A folder
// that is merely named like an image holds ordinary files.
func IsDiscTitle(name string) bool {
	image, _, ok := discimage.Split(Decode(name))
	if !ok {
		return false
	}
	info, err := osStat(image)
	return err == nil && info.Mode().IsRegular()
}

// InDiscImage reports whether name is a disc image or a path inside one. Code
// that looks for posters, subtitles and other files beside a title lists such
// a folder, which holds none.
func InDiscImage(name string) bool {
	if !discimage.IsImage(name) {
		return IsDiscTitle(name)
	}
	info, err := osStat(Decode(name))
	return err == nil && info.Mode().IsRegular()
}

func discTitleOpenError(op, name string) error {
	return &fs.PathError{Op: op, Path: name, Err: ErrDiscTitle}
}

// discTitleError wraps err as an operation on a file does. A title or image
// that is gone is a plain fs.ErrNotExist, because os.IsNotExist does not look
// inside wrapped errors.
func discTitleError(op, name string, err error) error {
	if errors.Is(err, fs.ErrNotExist) {
		err = fs.ErrNotExist
	}
	return &fs.PathError{Op: op, Path: name, Err: err}
}

func statDiscTitle(name string) (os.FileInfo, error) {
	_, _, info, err := discimage.Lookup(Decode(name))
	if err != nil {
		return nil, discTitleError("stat", name, err)
	}
	return encodedInfo(info), nil
}

func openDiscTitle(name string) (Reader, error) {
	f, err := discimage.OpenTitle(Decode(name))
	if err != nil {
		return nil, discTitleError("open", name, err)
	}
	return f, nil
}

func evalDiscTitleSymlinks(name string) (string, error) {
	image, inner, _ := discimage.Split(Decode(name))
	resolved, err := filepath.EvalSymlinks(image)
	if err != nil {
		return "", err
	}
	return Encode(filepath.Join(resolved, filepath.FromSlash(inner))), nil
}

// discInputArgs replaces every disc title in the arguments of an FFmpeg or
// ffprobe launch with the URL of its bytes in the image, and lets that input
// use the protocols the URL needs. It runs after the media guard, so each
// input already has its restrictions before it.
func discInputArgs(args []string) []string {
	var out []string
	whitelist := -1 // the pending input's -protocol_whitelist value
	for i, arg := range args {
		if i > 0 && args[i-1] == protocolWhitelistOption {
			whitelist = i
			continue
		}
		if _, _, ok := discimage.Split(Decode(arg)); ok && !strings.HasPrefix(arg, "-") {
			if image, title, _, err := discimage.Lookup(Decode(arg)); err == nil {
				// On an error the path stays, and FFmpeg reports it.
				if url, protocols, err := discimage.FFmpegInput(image, title); err == nil {
					if out == nil {
						out = slices.Clone(args)
					}
					out[i] = url
					if whitelist >= 0 {
						out[whitelist] = joinProtocols(out[whitelist], protocols)
					}
				}
			}
		}
		if i > 0 && args[i-1] == "-i" {
			whitelist = -1
		}
	}
	if out == nil {
		return args
	}
	return out
}

func joinProtocols(have, need string) string {
	list := strings.Split(have, ",")
	for _, p := range strings.Split(need, ",") {
		if !slices.Contains(list, p) {
			list = append(list, p)
		}
	}
	return strings.Join(list, ",")
}
