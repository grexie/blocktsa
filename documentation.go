package main

import (
	"bytes"
	"encoding/json"
	"html/template"
	"io/fs"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/russross/blackfriday/v2"
)

type operation struct{ Method, Path, Summary string }
type guide struct {
	Name, URL, Description, Source, Raw, RawLabel string
	Body                                          template.HTML
	Operations                                    []operation
	Code                                          string
}
type pageData struct {
	Title, Description string
	App, Docs, Sponsor bool
	Stream             string
	Statistics         *statisticsView
	Explorer           *explorerView
	Page               *guide
	Pages              []guide
}

var layout = template.Must(template.New("site.html").Funcs(template.FuncMap{"identifier": pageIdentifier, "utc": pageTime, "readableUTC": func(t time.Time) string { return t.UTC().Format("2 Jan 2006 · 15:04:05 UTC") }}).ParseFS(site, "templates/site.html", "templates/views.html"))
var appPage = renderPage(pageData{App: true, Title: "BlockTSA — Time passes. Proof remains.", Description: "Create and independently verify a timestamp for a document. Free and open source."})
var sponsorPage = renderPage(pageData{Sponsor: true, Title: "Sponsor BlockTSA", Description: "Help keep independently verifiable timestamps free for everyone through voluntary GitHub sponsorship."})
var docPages = documentationPages()

func renderPage(data pageData) []byte {
	var buf bytes.Buffer
	if err := layout.Execute(&buf, data); err != nil {
		panic(err)
	}
	return buf.Bytes()
}

func sendPage(w http.ResponseWriter, body []byte) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write(body)
}

func documentationPages() map[string][]byte {
	pages := []guide{
		{Name: "Merkle protocol", URL: "/protocol", Description: "How a document hash becomes a Merkle commitment and a verifiable blockchain record.", Source: "PROTOCOL.md", Raw: "/PROTOCOL.md", RawLabel: "View Markdown source"},
		{Name: "Proof file format", URL: "/docs/proof-file", Description: "Decode a portable proof and check its document hash, Merkle path and blockchain evidence.", Source: "docs/proof-file.md"},
		{Name: "API and client examples", URL: "/docs/api", Description: "Submit a hash and retrieve a proof with curl, Go, Python or JavaScript.", Source: "docs/api.md"},
		{Name: "Self-hosting", URL: "/docs/operations", Description: "Run the service, configure a wallet and back up your database.", Source: "docs/operations.md"},
		{Name: "Architecture", URL: "/docs/architecture", Description: "How BlockTSA stores submissions, recovers transactions and checks finality.", Source: "docs/architecture.md"},
		{Name: "Agent skill", URL: "/docs/agent-skill", Description: "Use BlockTSA from an agent or download the skill file.", Source: "skills/blocktsa/SKILL.md", Raw: "/SKILL.md", RawLabel: "Get SKILL.md"},
		{Name: "OpenAPI reference", URL: "/docs/openapi", Description: "Browse the HTTP endpoints and download the OpenAPI specification.", Source: "docs/openapi.json", Raw: "/openapi.json", RawLabel: "Get the OpenAPI JSON"},
		{Name: "Smart contract", URL: "/docs/contract", Description: "Read the Solidity contract that records both halves of a Merkle root.", Source: "contract/BlockTSA.sol", Raw: "/contract/BlockTSA.sol", RawLabel: "View Solidity source"},
	}
	for i := range pages {
		g := &pages[i]
		var files fs.FS = site
		if g.Source == "contract/BlockTSA.sol" {
			files = contractFiles
		}
		data, err := fs.ReadFile(files, g.Source)
		if err != nil {
			panic(err)
		}
		switch g.Source {
		case "docs/openapi.json":
			var spec struct {
				Paths map[string]map[string]struct{ Summary string }
			}
			if err := json.Unmarshal(data, &spec); err != nil {
				panic(err)
			}
			for path, methods := range spec.Paths {
				for method, item := range methods {
					g.Operations = append(g.Operations, operation{strings.ToUpper(method), path, item.Summary})
				}
			}
			sort.Slice(g.Operations, func(i, j int) bool {
				a, b := g.Operations[i], g.Operations[j]
				if a.Path == b.Path {
					return a.Method < b.Method
				}
				return a.Path < b.Path
			})
		case "contract/BlockTSA.sol":
			g.Code = string(data)
		default:
			source := string(data)
			if strings.HasPrefix(source, "---\n") {
				_, source, _ = strings.Cut(source, "\n---\n")
			}
			// Each packaged Markdown file starts with a title. The shared layout supplies the page heading.
			_, body, _ := strings.Cut(strings.TrimSpace(source), "\n")
			renderer := blackfriday.NewHTMLRenderer(blackfriday.HTMLRendererParameters{Flags: blackfriday.SkipHTML | blackfriday.Safelink})
			g.Body = template.HTML(blackfriday.Run([]byte(body), blackfriday.WithRenderer(renderer)))
		}
	}
	index := pageData{Title: "Documentation · BlockTSA", Description: "Timestamp a document, verify a proof or run your own BlockTSA service.", Docs: true, Pages: pages}
	home := renderPage(index)
	routes := map[string][]byte{"/documentation": home, "/docs": home, "/docs/": home}
	for i := range pages {
		g := &pages[i]
		detail := pageData{Title: g.Name + " · BlockTSA", Description: g.Description, Docs: true, Page: g, Pages: pages}
		routes[g.URL] = renderPage(detail)
		if strings.HasPrefix(g.Source, "docs/") && strings.HasSuffix(g.Source, ".md") {
			routes["/"+g.Source] = routes[g.URL]
		}
	}
	return routes
}
