package openstreamer

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"time"
)

// AssetsService reads and changes the assets: the images and the fonts of the watermarks.
type AssetsService interface {
	// List returns every asset, by name.
	List(ctx context.Context) ([]Asset, error)

	// Get reads an asset's bytes. It takes [IfNoneMatch] and [ByteRange].
	Get(ctx context.Context, name string, opts ...CallOption) (*Download, error)

	// Put uploads an asset, whose name ends in .png, .jpg, .jpeg, .ttf or .otf, and gives it to the streams
	// that name it. It does not close r. It takes [IfMatch] and [IfAbsent].
	Put(ctx context.Context, name string, r io.Reader, opts ...CallOption) (*PutAssetResult, error)

	// Delete removes an asset. It fails with [CodeAssetInUse] while a stream or a template names it. It takes
	// [IfMatch].
	Delete(ctx context.Context, name string, opts ...CallOption) error
}

type assetsService struct{ c *core }

const assetsPath = "/api/v1/assets"

// Asset is one image or font.
type Asset struct {
	Name     string    `json:"name"`
	Kind     string    `json:"kind"` // image or font
	Type     string    `json:"type"` // the media type
	Size     int64     `json:"size"`
	Modified time.Time `json:"modified"`
	ETag     string    `json:"etag"`
	UsedBy   []string  `json:"used_by"` // the streams that name it
}

// PutAssetResult is the answer to an asset's upload.
type PutAssetResult struct {
	Asset
	Refreshed []AssetRefresh `json:"refreshed"` // the running streams that took the new bytes
	Retried   []Outcome      `json:"retried"`   // the stopped streams that were tried again
	Created   bool           `json:"-"`         // there was no such asset before
}

// AssetRefresh is what one stream did with an asset's new bytes.
type AssetRefresh struct {
	Stream string `json:"stream"`
	OK     bool   `json:"ok"`
	Error  string `json:"error,omitempty"`
}

func assetPath(name string) (string, error) {
	seg, err := segment("asset name", name)
	return assetsPath + "/" + seg, err
}

func (s *assetsService) List(ctx context.Context) ([]Asset, error) {
	var out struct {
		Assets []Asset `json:"assets"`
	}
	if _, err := s.c.get(ctx, assetsPath, nil, &out); err != nil {
		return nil, err
	}
	return out.Assets, nil
}

func (s *assetsService) Get(ctx context.Context, name string, opts ...CallOption) (*Download, error) {
	path, err := assetPath(name)
	if err != nil {
		return nil, err
	}
	return s.c.download(ctx, path, opts)
}

func (s *assetsService) Put(ctx context.Context, name string, r io.Reader, opts ...CallOption) (*PutAssetResult, error) {
	path, err := assetPath(name)
	if err != nil {
		return nil, err
	}
	var out PutAssetResult
	if out.Created, err = s.c.upload(ctx, path, r, &out, opts); err != nil {
		return nil, err
	}
	return &out, nil
}

func (s *assetsService) Delete(ctx context.Context, name string, opts ...CallOption) error {
	path, err := assetPath(name)
	if err != nil {
		return err
	}
	return s.c.delete(ctx, path, opts)
}

// VODService reads and changes the files of the VOD library, which VOD inputs play.
type VODService interface {
	// Mounts returns the mounts, by name.
	Mounts(ctx context.Context) ([]VODMount, error)

	// List returns one directory of a mount. dir "" is the root.
	List(ctx context.Context, mount, dir string) (*VODListing, error)

	// Get reads a file of a mount. It takes [IfNoneMatch] and [ByteRange].
	Get(ctx context.Context, mount, path string, opts ...CallOption) (*Download, error)

	// Put uploads a file, .ts, .mp4, .m4v or .mov, and makes the directories of its path. It streams r and does
	// not close it. It takes [IfMatch] and [IfAbsent].
	Put(ctx context.Context, mount, path string, r io.Reader, opts ...CallOption) (*PutVODResult, error)

	// Delete removes a file. It fails with [CodeVODFileInUse] while a stream uses it. It takes [IfMatch].
	Delete(ctx context.Context, mount, path string, opts ...CallOption) error
}

type vodService struct{ c *core }

const vodPath = "/api/v1/vod"

// VODMount is one mount of the library.
type VODMount struct {
	Name      string   `json:"name"` // the scheme of its inputs
	Available bool     `json:"available"`
	UsedBy    []string `json:"used_by"`
}

// VODEntry is one file or directory of a mount.
type VODEntry struct {
	Name     string    `json:"name"`
	Path     string    `json:"path"` // from the mount's root
	Dir      bool      `json:"dir"`
	Size     int64     `json:"size"`
	Modified time.Time `json:"modified"`
	ETag     string    `json:"etag"`
	Input    string    `json:"input"` // the URL of an input that plays the file
	UsedBy   []string  `json:"used_by"`
}

// VODListing is one directory of a mount.
type VODListing struct {
	Mount     string     `json:"mount"`
	Dir       string     `json:"dir"`
	Entries   []VODEntry `json:"entries"` // the directories, then the files, by name
	Truncated bool       `json:"truncated"`
}

// PutVODResult is the answer to a VOD file's upload.
type PutVODResult struct {
	VODEntry
	Created bool `json:"-"` // there was no such file before
}

func vodFile(mount, path string) (string, error) {
	m, err := segment("mount name", mount)
	if err != nil {
		return "", err
	}
	p, err := filePath(path)
	return vodPath + "/" + m + "/files/" + p, err
}

func (s *vodService) Mounts(ctx context.Context) ([]VODMount, error) {
	var out struct {
		Mounts []VODMount `json:"mounts"`
	}
	if _, err := s.c.get(ctx, vodPath, nil, &out); err != nil {
		return nil, err
	}
	return out.Mounts, nil
}

func (s *vodService) List(ctx context.Context, mount, dir string) (*VODListing, error) {
	m, err := segment("mount name", mount)
	if err != nil {
		return nil, err
	}
	q := url.Values{}
	if dir != "" {
		q.Set("dir", dir)
	}
	var out VODListing
	if _, err := s.c.get(ctx, vodPath+"/"+m+"/files", q, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (s *vodService) Get(ctx context.Context, mount, path string, opts ...CallOption) (*Download, error) {
	p, err := vodFile(mount, path)
	if err != nil {
		return nil, err
	}
	return s.c.download(ctx, p, opts)
}

func (s *vodService) Put(ctx context.Context, mount, path string, r io.Reader, opts ...CallOption) (*PutVODResult, error) {
	p, err := vodFile(mount, path)
	if err != nil {
		return nil, err
	}
	var out PutVODResult
	if out.Created, err = s.c.upload(ctx, p, r, &out, opts); err != nil {
		return nil, err
	}
	return &out, nil
}

func (s *vodService) Delete(ctx context.Context, mount, path string, opts ...CallOption) error {
	p, err := vodFile(mount, path)
	if err != nil {
		return err
	}
	return s.c.delete(ctx, p, opts)
}

// upload puts a file's bytes, and reports whether the file is new.
func (c *core) upload(ctx context.Context, path string, r io.Reader, out any, opts []CallOption) (created bool, err error) {
	resp, err := c.do(ctx, call{
		method: http.MethodPut, path: path, body: r, contentType: "application/octet-stream", opts: opts,
	}, out)
	return err == nil && resp.status == http.StatusCreated, err
}
