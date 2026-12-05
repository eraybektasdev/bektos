// fakes3 is a tiny S3 stand-in for the e2e test (path-style PUT/GET/DELETE/ListObjectsV2, objects on disk).
// It only checks that a SigV4 Authorization header is present; it is NOT a conformance test of the real service.
package main

import (
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

func main() {
	root := os.Args[1]
	http.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.Header.Get("Authorization"), "AWS4-HMAC-SHA256 ") || !strings.Contains(r.Header.Get("Authorization"), "Credential=testkey/") {
			http.Error(w, `<Error><Code>AccessDenied</Code><Message>bad credentials</Message></Error>`, 403)
			return
		}
		p := strings.TrimPrefix(r.URL.Path, "/")
		bucket, key, _ := strings.Cut(p, "/")
		dir := filepath.Join(root, bucket)
		switch {
		case r.Method == "GET" && key == "" && r.URL.Query().Get("list-type") == "2":
			prefix := r.URL.Query().Get("prefix")
			var keys []string
			filepath.Walk(dir, func(f string, i os.FileInfo, e error) error {
				if e == nil && !i.IsDir() {
					rel, _ := filepath.Rel(dir, f)
					if strings.HasPrefix(rel, prefix) {
						keys = append(keys, rel)
					}
				}
				return nil
			})
			sort.Strings(keys)
			fmt.Fprint(w, `<ListBucketResult><IsTruncated>false</IsTruncated>`)
			for _, k := range keys {
				st, _ := os.Stat(filepath.Join(dir, k))
				fmt.Fprintf(w, "<Contents><Key>%s</Key><Size>%d</Size></Contents>", xmlEsc(k), st.Size())
			}
			fmt.Fprint(w, `</ListBucketResult>`)
		case r.Method == "PUT" && key != "":
			f := filepath.Join(dir, key)
			os.MkdirAll(filepath.Dir(f), 0o755)
			o, _ := os.Create(f)
			io.Copy(o, r.Body)
			o.Close()
		case r.Method == "GET" && key != "":
			f, err := os.Open(filepath.Join(dir, key))
			if err != nil {
				http.Error(w, `<Error><Code>NoSuchKey</Code></Error>`, 404)
				return
			}
			defer f.Close()
			io.Copy(w, f)
		case r.Method == "DELETE" && key != "":
			os.Remove(filepath.Join(dir, key))
			w.WriteHeader(204)
		default:
			http.Error(w, "unsupported", 400)
		}
	})
	http.ListenAndServe("127.0.0.1:9000", nil)
}

func xmlEsc(s string) string { var b strings.Builder; xml.EscapeText(&b, []byte(s)); return b.String() }
