package storage

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func newFake(h http.HandlerFunc) *httptest.Server { return httptest.NewServer(h) }

const (
	awsKey    = "AKIAIOSFODNN7EXAMPLE"
	awsSecret = "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY"
)

var awsTime = time.Date(2013, 5, 24, 0, 0, 0, 0, time.UTC)

// Known-answer vectors from "Signature Calculations for the Authorization
// Header" in the AWS S3 documentation (examplebucket, 24 May 2013).
func TestSigV4KnownAnswers(t *testing.T) {
	t.Run("GET object with Range", func(t *testing.T) {
		req, _ := http.NewRequest("GET", "https://examplebucket.s3.amazonaws.com/test.txt", nil)
		req.Header.Set("Range", "bytes=0-9")
		signRequest(req, emptySHA, awsKey, awsSecret, "us-east-1", "s3", awsTime)
		want := "AWS4-HMAC-SHA256 Credential=AKIAIOSFODNN7EXAMPLE/20130524/us-east-1/s3/aws4_request," +
			"SignedHeaders=host;range;x-amz-content-sha256;x-amz-date," +
			"Signature=f0e8bdb87c964420e857bd35b5d6ed310bd44f0170aba48dd91039c6036bdb41"
		checkAuth(t, req, want)
	})
	t.Run("PUT object", func(t *testing.T) {
		req, _ := http.NewRequest("PUT", "https://examplebucket.s3.amazonaws.com/test$file.text", nil)
		req.Header.Set("Date", "Fri, 24 May 2013 00:00:00 GMT")
		req.Header.Set("X-Amz-Storage-Class", "REDUCED_REDUNDANCY")
		signRequest(req, "44ce7dd67c959e0d3524ffac1771dfbba87d2b6b4b4e99e42034a8b803f8b072",
			awsKey, awsSecret, "us-east-1", "s3", awsTime)
		want := "AWS4-HMAC-SHA256 Credential=AKIAIOSFODNN7EXAMPLE/20130524/us-east-1/s3/aws4_request," +
			"SignedHeaders=date;host;x-amz-content-sha256;x-amz-date;x-amz-storage-class," +
			"Signature=98ad721746da40c64f1a55b78f14c238d841ea1380cd77a1b5971af0ece108bd"
		checkAuth(t, req, want)
	})
	t.Run("GET bucket lifecycle", func(t *testing.T) {
		req, _ := http.NewRequest("GET", "https://examplebucket.s3.amazonaws.com/?lifecycle", nil)
		signRequest(req, emptySHA, awsKey, awsSecret, "us-east-1", "s3", awsTime)
		want := "AWS4-HMAC-SHA256 Credential=AKIAIOSFODNN7EXAMPLE/20130524/us-east-1/s3/aws4_request," +
			"SignedHeaders=host;x-amz-content-sha256;x-amz-date," +
			"Signature=fea454ca298b7da1c68078a5d1bdbfbbe0d65c699e0f91ac7a200a0136783543"
		checkAuth(t, req, want)
	})
	t.Run("GET bucket list", func(t *testing.T) {
		req, _ := http.NewRequest("GET", "https://examplebucket.s3.amazonaws.com/?max-keys=2&prefix=J", nil)
		signRequest(req, emptySHA, awsKey, awsSecret, "us-east-1", "s3", awsTime)
		want := "AWS4-HMAC-SHA256 Credential=AKIAIOSFODNN7EXAMPLE/20130524/us-east-1/s3/aws4_request," +
			"SignedHeaders=host;x-amz-content-sha256;x-amz-date," +
			"Signature=34b48302e7b5fa45bde8084f4b7868a86f0a534bc59db6670ed5711ef69dc6f7"
		checkAuth(t, req, want)
	})
}

func checkAuth(t *testing.T, req *http.Request, want string) {
	t.Helper()
	got := strings.ReplaceAll(req.Header.Get("Authorization"), ", ", ",")
	if got != want {
		t.Errorf("Authorization\n got %s\nwant %s", got, want)
	}
}

func TestURIEncode(t *testing.T) {
	cases := []struct {
		in        string
		keepSlash bool
		want      string
	}{
		{"abc-_.~09AZaz", false, "abc-_.~09AZaz"},
		{"a b/c$d+e", true, "a%20b/c%24d%2Be"},
		{"a/b", false, "a%2Fb"},
		{"é", false, "%C3%A9"},
	}
	for _, c := range cases {
		if got := uriEncode(c.in, c.keepSlash); got != c.want {
			t.Errorf("uriEncode(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestCanonicalQuerySorted(t *testing.T) {
	q := url.Values{"prefix": {"J"}, "max-keys": {"2"}, "a b": {"c&d"}}
	if got, want := canonicalQuery(q), "a%20b=c%26d&max-keys=2&prefix=J"; got != want {
		t.Errorf("got %q want %q", got, want)
	}
}
