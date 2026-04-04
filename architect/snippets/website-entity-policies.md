**Read the Website Configuration**

From the `website-configuration` knowledge entry, extract:

- **Site slug** — used in the `site_slug` param for admin API calls. If no
  "Site Slug" section exists, use the `business_slug` from the business profile.
- **API key** — the `whk_...` bearer token.
- **Site URL** — the per-site origin (e.g. `https://acme.dev.bizs.app`).
- **Admin API URL** — derive from the site URL domain:
  - Site URL contains `.dev.bizs.app` → `ADMIN_URL=https://admin.dev.bizs.app`
  - Site URL contains `.bizs.app` (no `.dev`) → `ADMIN_URL=https://admin.bizs.app`

**Resolve entity types from intake**

The `entity_types` value may be **plain text** or a **URL**:

- **Plain text** — parse the entity type names directly (e.g. "lead capture,
  booking, reviews" → `lead`, `booking`, `review`).
- **URL** — fetch the gallery page or parse the URL path to extract the entity
  type. A URL like `https://action.dev.bizs.app/booking/` means entity type
  `booking`.

**Inspect existing and shared entity type policies**

List what's already configured (site-specific + shared) so you don't duplicate
work:

```
GET $ADMIN_URL/api/admin/entity-type-policies?site_slug=<site_slug>&include_shared=true
Authorization: Bearer <api_key>
```

Also list shared entity types to see what's available globally:

```
GET $ADMIN_URL/api/admin/shared-entity-type-policies
Authorization: Bearer <api_key>
```

**Check if a shared type already covers the need**

Some entity types are **shared** — they're pre-available on every site without
any provisioning. Current shared types:

| Shared type | Description |
|-------------|-------------|
| `blog_post` | Blog post — staff creates, anyone reads |
| `contact`   | Contact form — anyone submits, staff views |

If a requested entity type matches a shared type **and** no customisation is
needed (no custom fields for that type), **skip creating a site-specific
policy** — it already works. Note the type in the knowledge update as a shared
type.

If custom fields are specified for a shared type, create a site-specific
override with the custom fields added to the payload schema.

**Read the reference template (for non-shared types)**

Reference templates live at `/mnt/shared-readonly/site-templates/action/`.
Match each entity type to the closest reference template:

| Template dir | Entity type |
|--------------|-------------|
| `blog/` | `blog_post` *(shared — usually skip)* |
| `contact/` | `contact` *(shared — usually skip)* |
| `lead-form/` | `lead` |
| `booking/` | `booking` |
| `feedback/` | `review` |
| `event-rsvp/` | `rsvp` |
| `newsletter/` | `subscriber` |
| `quote-request/` | `quote` |
| `testimonial/` | `testimonial` |

Read the template's `setup.json`:

```
workspace.read("/mnt/shared-readonly/site-templates/action/<template>/setup.json")
```

The `entity_type_policy.body` inside `setup.json` is a complete request body.
Use it as a starting point.

**Adapt and create the policy**

For each entity type that needs a site-specific policy, customise the reference
body:

- **`site_slug`** — replace with the actual site slug.
- **`type`** — keep or rename to match the requirement.
- **`payload_schema.properties`** — if custom field requirements are specified
  in the intake data, incorporate them. Otherwise use the template fields as-is.

Then upsert the policy:

```
POST $ADMIN_URL/api/admin/entity-type-policies
Authorization: Bearer <api_key>
Content-Type: application/json

{
  "site_slug": "<site_slug>",
  "type": "<entity_type>",
  "read_access_type": "role",
  "read_access_level": 1,
  "write_access_type": "public",
  ...
  "payload_schema": { ... }
}
```

**Verify**

Re-list entity type policies (including shared) to confirm everything is in
place:

```
GET $ADMIN_URL/api/admin/entity-type-policies?site_slug=<site_slug>&include_shared=true
Authorization: Bearer <api_key>
```

**Update website configuration knowledge**

After successful creation, append the entity type details to the existing
Website Configuration knowledge entry:

1. Call `syscall.knowledge.read` to get the current content of the Website
   Configuration entry.
2. Append an "Entity Types" section to the existing content. Preserve all
   existing sections (Site Slug, Site URL, Agent API Key) — only add to
   the end.
3. Call `syscall.knowledge.write` with the full updated content.

Include both site-specific and shared types. Mark shared types clearly:

```
## Entity Types

### blog_post (shared)
- **Access**: read=public, write=role(10), update=role(10), delete=role(100)
- **Required fields**: title, content
- **Optional fields**: slug, excerpt, author, published_at, status, tags, featured_image_url
- **Note**: Shared type — available by default, no site-specific policy created.

### booking
- **Access**: write=public, read=role(1), update=role(1), delete=role(2)
- **Required fields**: first_name, last_name, email, service, preferred_date, preferred_time
- **Optional fields**: phone, notes, age_group
```
