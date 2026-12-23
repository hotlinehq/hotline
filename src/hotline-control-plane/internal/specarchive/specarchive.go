// Package specarchive has the files of a spec that is split over several as one, a
// zip archive. So a version of a spec keeps one file as it came, whatever that is.
package specarchive

import (
	"archive/zip"
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"io"
	"strings"
)

// The most that the files of one spec may be together. They are fetched one
// after another, and about 1,000 come in the time an import has.
const (
	MaxFiles = 1_000
	MaxSize  = 10 << 20
)

// ErrUnreadable is returned for an archive that Read does not take.
var ErrUnreadable = errors.New("the file is a zip archive that Hotline cannot read")

// File is one file of a spec, with the web address that others know it by, and the one
// where it really is, which its own references start from.
type File struct {
	Address, Really string
	Content         []byte
}

const scheme = "https://"

// noFolder ends each name: one that ended with / would be a folder. An address of a
// spec holds no #.
const noFolder = "#"

// Write makes an archive of the files, the one that points to the others first. The
// same files give the same archive.
func Write(files []File) ([]byte, error) {
	var archive bytes.Buffer
	writer := zip.NewWriter(&archive)
	for _, file := range files {
		header := zip.FileHeader{Name: strings.TrimPrefix(file.Address, scheme) + noFolder, Method: zip.Deflate}
		if file.Really != file.Address {
			header.Comment = file.Really
		}
		entry, err := writer.CreateHeader(&header)
		if err == nil {
			_, err = entry.Write(file.Content)
		}
		if err != nil {
			return nil, err
		}
	}
	err := writer.Close()
	return archive.Bytes(), err
}

// Is says whether a file is an archive. No YAML or JSON begins like one.
func Is(file []byte) bool { return bytes.HasPrefix(file, []byte("PK\x03\x04")) }

// Read gives the files of an archive, one at least, as Write took them.
func Read(archive []byte) ([]File, error) {
	reader, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnreadable, err)
	}
	if len(reader.File) == 0 || len(reader.File) > MaxFiles {
		return nil, fmt.Errorf("%w: it has %d files, and may have %d", ErrUnreadable, len(reader.File), MaxFiles)
	}
	left := int64(MaxSize)
	files := make([]File, 0, len(reader.File))
	for _, entry := range reader.File {
		content, err := contentOf(entry, left)
		if err != nil {
			return nil, fmt.Errorf("%w: %w", ErrUnreadable, err)
		}
		left -= int64(len(content))
		address := scheme + strings.TrimSuffix(entry.Name, noFolder)
		files = append(files, File{address, cmp.Or(entry.Comment, address), content})
	}
	return files, nil
}

var errTooLarge = errors.New("its files are larger than 10 MiB together")

// contentOf reads a file of an archive. What the archive says of its size may be
// wrong, on purpose too.
func contentOf(entry *zip.File, most int64) ([]byte, error) {
	reader, err := entry.Open()
	if err != nil {
		return nil, err
	}
	content, err := io.ReadAll(io.LimitReader(reader, most+1))
	if err == nil && int64(len(content)) > most {
		err = errTooLarge
	}
	return content, errors.Join(err, reader.Close())
}
