# Documentation site

Jekyll, plain CSS and a little JavaScript, published to <https://y0f.github.io/asura/>.

You need Ruby 3.4.12, and Go for the API reference, which is generated from
[`internal/apidocs/openapi.yaml`](../internal/apidocs/openapi.yaml).

```sh
cd docs
gem install bundler -v 4.0.24 --no-document
bundle _4.0.24_ install
cd ..
make docs-check
```

That builds the site into `.build/docs` and checks its links, anchors, metadata
and files. To preview it:

```sh
go run ./cmd/apidocs
cd docs
bundle exec jekyll serve --destination ../.build/docs
```

Then open <http://127.0.0.1:4000/asura/>.

- A page needs a `permalink`, a `description` and an entry with a `group` in
  `_data/navigation.yml`. The sidebar, the previous and next links, the list of
  sections and the search index follow from that.
- Keep permalinks and heading IDs stable; other sites link to them.
- Put `{: .note}` or `{: .warning}` on the line below a paragraph to make it a callout.
- Put `{: .stacked}` below a table of two columns with long text in both, so that phones show
  one column below the other.
- The colours in `assets/site.css` are those of `web/css/tokens.css`. Change them together.
- The server's own `/api/docs` uses `site.css`, `api.css`, `site.js` and `api.js` too.
- Everything must work without JavaScript, except search, copying, heading links
  and the request tester.
- `assets/dashboard.png` is the dashboard with sample data. Replace it when the
  interface changes.
