package extension

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

// OpenVSXURL is the Open VSX registry's API.
const OpenVSXURL = "https://open-vsx.org/api"

// OpenVSX is a client of an Open VSX registry's REST API: search, and
// download with the registry's SHA-256 checked.
type OpenVSX struct {
	Base   string       // the API's URL (OpenVSXURL)
	Client *http.Client // nil: http.DefaultClient
}

// Listing is an extension as a search lists it.
type Listing struct {
	Namespace   string `json:"namespace"`
	Name        string `json:"name"`
	Version     string `json:"version"`
	DisplayName string `json:"displayName"`
	Description string `json:"description"`
	Files       struct {
		Download string `json:"download"`
		SHA256   string `json:"sha256"`
	} `json:"files"`
}

// Title is the listing's display name, else its name.
func (l Listing) Title() string { return cmpOr(l.DisplayName, l.Name) }

// ID is namespace.name, as the pack the extension installs as is named.
func (l Listing) ID() string { return slug(l.Namespace) + "." + slug(l.Name) }

// Search lists up to size extensions matching query.
func (o OpenVSX) Search(ctx context.Context, query string, size int) ([]Listing, error) {
	q := url.Values{"query": {query}, "size": {fmt.Sprint(size)}}
	var res struct {
		Extensions []Listing `json:"extensions"`
		Error      string    `json:"error"`
	}
	if err := o.getJSON(ctx, o.base()+"/-/search?"+q.Encode(), &res); err != nil {
		return nil, err
	}
	if res.Error != "" {
		return nil, errors.New(res.Error)
	}
	return res.Extensions, nil
}

// Download fetches l's .vsix into dir and checks it against the
// registry's SHA-256 (refused when it has none, or another); it returns
// the file's path.
func (o OpenVSX) Download(ctx context.Context, l Listing, dir string) (string, error) {
	if l.Files.Download == "" || l.Files.SHA256 == "" {
		return "", fmt.Errorf("%s has no download with a checksum", l.Title())
	}
	sum, err := o.get(ctx, l.Files.SHA256, 1024)
	if err != nil {
		return "", fmt.Errorf("checksum: %w", err)
	}
	want := strings.ToLower(strings.TrimSpace(strings.Fields(string(sum) + " ")[0]))
	if _, err := hex.DecodeString(want); err != nil || len(want) != 64 {
		return "", fmt.Errorf("the registry's checksum for %s does not read", l.Title())
	}
	body, err := o.open(ctx, l.Files.Download)
	if err != nil {
		return "", err
	}
	defer body.Close()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	out, err := os.CreateTemp(dir, l.ID()+"-*.vsix")
	if err != nil {
		return "", err
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(out, h), io.LimitReader(body, maxArchive+1))
	err = errors.Join(err, out.Close())
	switch {
	case err != nil:
	case n > maxArchive:
		err = fmt.Errorf("%s is larger than %d MB", l.Title(), maxArchive>>20)
	case hex.EncodeToString(h.Sum(nil)) != want:
		err = fmt.Errorf("%s's download does not match the registry's checksum", l.Title())
	}
	if err != nil {
		os.Remove(out.Name())
		return "", err
	}
	return filepath.Clean(out.Name()), nil
}

func (o OpenVSX) base() string { return strings.TrimSuffix(cmpOr(o.Base, OpenVSXURL), "/") }

func (o OpenVSX) client() *http.Client {
	if o.Client != nil {
		return o.Client
	}
	return http.DefaultClient
}

// open starts a GET of u, refusing an answer other than 200.
func (o OpenVSX) open(ctx context.Context, u string) (io.ReadCloser, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, http.NoBody)
	if err != nil {
		return nil, err
	}
	resp, err := o.client().Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, fmt.Errorf("%s: %s", u, resp.Status)
	}
	return resp.Body, nil
}

// get is u's body, up to limit bytes.
func (o OpenVSX) get(ctx context.Context, u string, limit int64) ([]byte, error) {
	body, err := o.open(ctx, u)
	if err != nil {
		return nil, err
	}
	defer body.Close()
	return io.ReadAll(io.LimitReader(body, limit))
}

func (o OpenVSX) getJSON(ctx context.Context, u string, v any) error {
	b, err := o.get(ctx, u, 4<<20)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}
