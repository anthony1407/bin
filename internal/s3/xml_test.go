package s3

import (
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
)

// Request bodies are accepted with or without the S3 namespace, as AWS does:
// minio-go (so mc) and older SDKs leave it out.
func TestReadXMLBodyNamespace(t *testing.T) {
	for _, body := range []string{
		`<VersioningConfiguration><Status>Enabled</Status></VersioningConfiguration>`,
		`<VersioningConfiguration xmlns="http://s3.amazonaws.com/doc/2006-03-01/"><Status>Enabled</Status></VersioningConfiguration>`,
	} {
		var v versioningConfiguration
		if _, err := readXMLBody(httptest.NewRequest("PUT", "/b?versioning", strings.NewReader(body)), &v); err != nil || v.Status != "Enabled" {
			t.Errorf("%s: %+v %v", body, v, err)
		}
	}
	var tg tagging
	body := `<Tagging><TagSet><Tag><Key>team</Key><Value>media</Value></Tag></TagSet></Tagging>`
	if _, err := readXMLBody(httptest.NewRequest("PUT", "/b?tagging", strings.NewReader(body)), &tg); err != nil ||
		len(tg.TagSet.Tag) != 1 || tg.TagSet.Tag[0].Value != "media" {
		t.Errorf("tagging without namespace: %+v %v", tg, err)
	}
	// A body of another type, or another namespace, is still refused.
	var v versioningConfiguration
	for _, bad := range []string{`<Tagging><TagSet/></Tagging>`, `<VersioningConfiguration xmlns="urn:other"><Status>Enabled</Status></VersioningConfiguration>`} {
		if _, err := readXMLBody(httptest.NewRequest("PUT", "/b?versioning", strings.NewReader(bad)), &v); err == nil {
			t.Errorf("accepted %s", bad)
		}
	}
}

// The two list bodies fit at their largest; the others stay small, and a
// list may not hold more entries than S3 allows.
func TestXMLBodyLimits(t *testing.T) {
	parts := func(n int) string {
		var b strings.Builder
		b.WriteString("<CompleteMultipartUpload>")
		for i := range n {
			fmt.Fprintf(&b, "\n  <Part>\n    <PartNumber>%d</PartNumber>\n    <ETag>&quot;%032d&quot;</ETag>\n    <ChecksumSHA256>%044d</ChecksumSHA256>\n  </Part>", i+1, i, i)
		}
		return b.String() + "\n</CompleteMultipartUpload>"
	}
	body := parts(10000)
	if len(body) <= maxXMLBody {
		t.Fatalf("the test body is only %d bytes", len(body))
	}
	var in completeMultipartUpload
	if _, err := readXMLUpTo(httptest.NewRequest("POST", "/b/k", strings.NewReader(body)), &in, maxXMLList); err != nil || len(in.Parts) != 10000 {
		t.Fatalf("10,000 parts: %d, %v", len(in.Parts), err)
	}
	if p := in.Parts[9999]; p.PartNumber != 10000 || p.ETag != fmt.Sprintf(`"%032d"`, 9999) || p.ChecksumSHA256 != fmt.Sprintf("%044d", 9999) {
		t.Errorf("last part: %+v", p)
	}
	in = completeMultipartUpload{}
	if _, err := readXMLUpTo(httptest.NewRequest("POST", "/b/k", strings.NewReader(parts(10001))), &in, maxXMLList); err == nil {
		t.Error("10,001 parts accepted")
	}
	var tg tagging
	big := "<Tagging><TagSet/>" + strings.Repeat(" ", maxXMLBody) + "</Tagging>"
	if _, err := readXMLBody(httptest.NewRequest("PUT", "/b?tagging", strings.NewReader(big)), &tg); err == nil {
		t.Error("a tagging body over 1 MiB was accepted")
	}
}
