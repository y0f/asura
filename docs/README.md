# Documentation site

Jekyll and plain CSS, published to <https://y0f.github.io/asura/>.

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

- A page needs a `permalink`, a `description` and an entry in
  `_data/navigation.yml`.
- Keep permalinks and heading IDs stable; other sites link to them.
- Everything must work without JavaScript, except the request tester.
