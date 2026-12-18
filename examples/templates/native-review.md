# Local review rules (example template)

This file is a template for `native_review.template`. Lines of the form
`<!-- upstream:Heading -->` or `<!-- upstream-own:Heading -->` are replaced, on
every sync, by the section with that exact heading from the upstream block
configured as `source_block`:

* `upstream:Heading` imports the section through the next heading of the same
  or a higher level.
* `upstream-own:Heading` imports the heading and its own text only, up to the
  next heading of any level.

The headings below are examples; use headings that exist in your upstream
block. If one is missing upstream, the sync fails and nothing is written.

## Entry rule

Local wording that replaces the upstream section on purpose. List it under
`adapted_sections` so a change upstream is reported for review.

<!-- upstream:Atomic lifecycle -->

<!-- upstream-own:Delivery follows ordinary repository policy -->
