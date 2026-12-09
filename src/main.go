package main

import (
	"crypto/sha256"
	"encoding/json"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func sitePrefix(urlOverride string) string {
	raw := urlOverride
	if raw == "" {
		var site Site
		if data, err := os.ReadFile("site.json"); err == nil && json.Unmarshal(data, &site) == nil {
			raw = site.URL
		}
	}
	if u, err := url.Parse(strings.TrimRight(raw, "/")); err == nil {
		return strings.TrimRight(u.Path, "/")
	}
	return ""
}

func watchFingerprint() [32]byte {
	h := sha256.New()
	for _, root := range []string{"site.json", "content", "templates", "static"} {
		_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if d.IsDir() {
				if strings.HasPrefix(d.Name(), ".") {
					return filepath.SkipDir
				}
				return nil
			}
			info, err := d.Info()
			if err != nil {
				return nil
			}
			fmt.Fprintf(h, "%s|%d|%d\n", p, info.Size(), info.ModTime().UnixNano())
			return nil
		})
	}
	return sha256.Sum256(h.Sum(nil))
}

func watchAndRebuild(opts Options, interval time.Duration) {
	last := watchFingerprint()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for range ticker.C {
		cur := watchFingerprint()
		if cur == last {
			continue
		}
		last = cur
		log.Printf("Change detected, rebuilding...")
		if err := build(opts); err != nil {
			log.Printf("Rebuild failed (keeping previous output): %v", err)
		}
	}
}

func main() {
	if len(os.Args) > 1 && os.Args[1] == "new" {
		if err := newPost(os.Args[2:], os.Stdout); err != nil {
			log.Fatal(err)
		}
		return
	}
	serve := flag.String("serve", "", "preview address, e.g. localhost:8080")
	watch := flag.Bool("watch", false, "watch content/templates/static and rebuild automatically while serving")
	var opts Options
	flag.StringVar(&opts.URL, "url", "", "override site URL (use http://localhost:8080 for preview)")
	flag.BoolVar(&opts.Drafts, "drafts", false, "also build draft posts")
	flag.StringVar(&opts.Out, "out", "public", "output directory")
	flag.Parse()
	if flag.NArg() != 0 {
		log.Fatal("unexpected arguments; use go run ./src new -h to create an article")
	}
	if err := build(opts); err != nil {
		log.Fatal(err)
	}
	if *serve != "" {
		if *watch {
			go watchAndRebuild(opts, 1500*time.Millisecond)
		}
		prefix := sitePrefix(opts.URL)
		out := opts.Out
		if out == "" {
			out = "public"
		}
		log.Printf("Preview: http://%s%s/ (serving %s, watch=%v)", *serve, prefix, out, *watch)
		log.Fatal(http.ListenAndServe(*serve, serveSitePrefix(out, prefix)))
	}
}
