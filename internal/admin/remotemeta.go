package admin

import (
	"net/http"

	"github.com/minio/minio-go/v7"

	"bin/internal/storage"
)

// What a copy to or from another server keeps besides the data and the
// content type: the standard headers of storage.StoredHeaders and the user
// metadata. Without Content-Encoding, for one, a browser would get the
// compressed bytes of a page and show them as they are.

// maxRemoteHeader bounds each header value taken from a remote.
const maxRemoteHeader = 4 << 10

// headersFromRemote picks the headers to store from a remote's response.
func headersFromRemote(h http.Header) map[string]string {
	headers := map[string]string{}
	for _, name := range storage.StoredHeaders {
		if v := h.Get(name); v != "" && len(v) <= maxRemoteHeader {
			headers[name] = v
		}
	}
	return headers
}

// remotePutOptions describes a local object to the remote that receives it.
// An Expires that is not a date cannot be sent and is left out.
func remotePutOptions(info storage.ObjectInfo) minio.PutObjectOptions {
	opts := minio.PutObjectOptions{
		ContentType:        info.ContentType,
		CacheControl:       info.Headers["Cache-Control"],
		ContentDisposition: info.Headers["Content-Disposition"],
		ContentEncoding:    info.Headers["Content-Encoding"],
		ContentLanguage:    info.Headers["Content-Language"],
		UserMetadata:       make(map[string]string, len(info.UserMeta)),
		PartSize:           replicationPartSize,
	}
	if t, err := http.ParseTime(info.Headers["Expires"]); err == nil {
		opts.Expires = t
	}
	// The prefix keeps the client from taking metadata named like a standard
	// header ("expires") for that header, which it refuses.
	for k, v := range info.UserMeta {
		opts.UserMetadata["X-Amz-Meta-"+k] = v
	}
	return opts
}
