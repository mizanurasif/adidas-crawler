# Detailed plan: scalable Adidas product crawler in Go

**Goal:** start from the men's page, follow links to product pages, extract every field in the Lazuli spec for 200-300 products, and export a spreadsheet. The code should handle a much larger crawl by adding workers, not by being rewritten.

## 1. Decisions I need from you

1. **Site access.** Will you ask Lazuli whether they have permission to crawl, or can supply saved pages? Steps 1-5 of the build don't depend on the answer. Step 6 does.
2. **Database.** I assume PostgreSQL in Docker. SQLite is easier for a reviewer to run, but limits us to one machine. Docker Desktop is installed here but wasn't running when I checked.

## 2. What I found on the live site

- `shop.adidas.jp/men/` now redirects to `www.adidas.jp/men`.
- `shop.adidas.jp/products/HB9386/` now redirects to `www.adidas.jp/-/HB9386.html`.
- Plain HTTP requests to all of these, and to `robots.txt`, returned 403 from the site's bot protection. I haven't seen a live page or its crawl rules.
- The spec's screenshots show an older site, with reviews from 2021. Some fields may have moved or disappeared, and the selectors in the screenshots are probably out of date.

**How I'll handle access**
- With approval, I try ordinary Chrome at a slow rate.
- I won't use stealth plugins, rotating proxies or CAPTCHA solving. If Chrome is refused too, we need saved pages from Lazuli.
- The crawler reads `robots.txt` first. If it can't, it stops unless a setting confirms we have permission.

## 3. Scope

- "Full web" means every link reachable from the seed that matches the allowed domain and URL rules. Both are settings, so another site can be added later with its own rules and parsers.
- Only products linked from men's listing pages are crawled. Coordinated products are recorded, but not followed, because they may be outside the men's section.
- The crawl stops at 300 saved products. If it finds fewer than 200, the report says so.

## 4. Architecture

```
seed URL
   |
   v
URL queue (PostgreSQL) <------ new links -------+
   |                                            |
   v                                            |
workers: claim -> rate limit -> fetch -> save raw page -> parse
                                                |
                                                v
                                    product tables -> export -> .xlsx
```

**Project layout**

```
cmd/crawler/        command line
cmd/fakesite/       local fake shop for demos and tests
internal/config/    settings and URL rules
internal/crawl/     worker loop, shutdown, stop conditions
internal/queue/     claim, retry, rate limit, product cap
internal/fetch/     HTTP, Chrome and saved-file fetchers
internal/parse/     listing, product and review parsers
internal/store/     schema, raw pages, product data
internal/export/    Excel workbook and coverage report
```

**Commands**
- `crawler crawl --workers 4 --max-products 300`: starts or resumes. Running it again in another terminal or machine adds workers.
- `crawler status`: counts by state, recent errors, and whether the site is paused.
- `crawler retry-failed`: puts failed URLs back in the queue.
- `crawler reparse`: rebuilds product data from saved pages without any requests.
- `crawler export --out products.xlsx`: writes the workbook.

**Libraries:** `pgx` for PostgreSQL, `goquery` for HTML, `excelize` for Excel, and `chromedp` only if Chrome is needed. Everything else uses the standard library.

## 5. Data model

- **`urls`**: normalized URL (unique), type (listing, product, reviews), state, attempts, next attempt time, lease token, lease expiry, last error, and the page it was found on.
- **`pages`**: compressed raw page, status code, final URL and fetch time.
- **`sites`**: next allowed request time, pause expiry and consecutive blocks. All workers share this row.
- **`crawl_state`**: product cap and slots used.
- **`products`**: one row per product number. Breadcrumb, image URLs, sizes, bullets and keywords are ordered arrays.
- **`size_measurements`**: product number, measurement, measurement order, size, size order, original text, number and unit.
- **`coordinated_products`**, **`special_functions`** and **`reviews`**: many rows per product, linked by product number.

**URL states:** `queued` → `working` → `done`, `skipped` or `failed`.

## 6. How a worker processes one URL

1. **Claim** the next URL. `SKIP LOCKED` stops two workers taking the same one:

```sql
UPDATE urls
SET status = 'working', attempts = attempts + 1,
    lease_token = gen_random_uuid(),
    lease_until = now() + interval '2 minutes'
WHERE id = (
  SELECT id FROM urls
  WHERE (status = 'queued'  AND next_attempt_at <= now())
     OR (status = 'working' AND lease_until < now())
  ORDER BY priority, id
  FOR UPDATE SKIP LOCKED
  LIMIT 1)
RETURNING id, url, kind, lease_token;
```

2. **Reserve a product slot** if it's a product page, in the same transaction. This keeps the total at 300 even with many workers. A product that fails for good gives its slot back.
3. **Wait for the site's next request time**, reserved in the `sites` row. The worker keeps extending its lease while it waits and fetches.
4. **Fetch and save the raw page.** If a page was already saved before a crash, skip the request.
5. **Check it's the right page.** A product page must contain its product number and name. A block page or empty shell is never saved as a product.
6. **Parse, then save** the data, new links and `done` state in one transaction. The save only succeeds if the lease token still matches, so a slow worker can't overwrite a newer result.

**Order:** reviews first, then products, then listings. Listing pages are fetched only when more products are needed.

## 7. Fault tolerance

- **Worker crash:** its lease expires and another worker takes the URL.
- **Timeout or 5xx:** retry after about 30 seconds, then 1, 2 and 4 minutes, with some randomness. After 5 attempts the URL is marked `failed` with the reason.
- **404 or 410:** marked `skipped`, no retry.
- **429:** the whole site pauses for the time the server asks, or 5 minutes, then resumes at half speed.
- **403:** the whole site pauses for 15 minutes, then one request tests it. A second block stops the crawl with a clear message. Blocked URLs return to the queue without losing an attempt.
- **Parser error:** the raw page is kept and the URL is marked `failed`. After a fix, `reparse` handles it.
- **Ctrl+C:** workers stop claiming, get 30 seconds to finish, then release their URLs.
- **Restart:** saves are upserts, so resuming creates no duplicates.
- **Database outage:** workers stop claiming and reconnect with growing delays.

## 8. Efficiency and scale

- **Speed is set by politeness, not worker count.** At one request every 2 seconds, about 700 requests (products, listings and reviews) take roughly 25 minutes. Extra workers can't beat that limit on one site.
- **Choosing workers:** enough to cover slow pages. If a page takes 5 seconds and we send one every 2 seconds, 3 workers are enough. The default is 4.
- **No wasted requests:** URLs are normalized (host, tracking parameters, fragments, trailing slash) and stored once. Connections are reused.
- **Growing further:** more sites means more worker processes. Raw pages move to object storage such as S3, and Chrome gets its own worker pool. A separate queue service is only worth adding if PostgreSQL becomes the bottleneck. The queue and page store sit behind interfaces for this reason.

## 9. Fields to extract

- **Basics:** page URL, breadcrumb, category, product name, price, image URLs, available sizes, sense of the size.
- **Size chart (top priority):** every measurement for every size, in the page's order, including columns hidden by horizontal scrolling. Measurement names aren't hard-coded, because they vary by product.
- **Description:** title, general text, bullet list.
- **Coordinated products:** name, price, product number, image URL, page URL.
- **Special functions:** name and description.
- **Review summary:** rating, number of reviews, recommended rate, and ratings for fit, length, quality and comfort.
- **Each review:** date, rating, title, description, reviewer ID. All review pages are followed.
- **Keywords:** in one column, separated by commas.

## 10. Spreadsheet

- **Products:** one row per product with all single-value fields, plus the size chart as readable text for quick checking.
- **SizeChart:** one row per product, measurement and size, with order columns, original text, number and unit.
- **Coordinated**, **Functions** and **Reviews:** one row per item, linked by product number.
- **Coverage:** how many products have each field, which have no size chart, and which URLs failed and why.
- Missing values stay blank and are never guessed. Text over Excel's 32,767-character cell limit is cut and listed in Coverage.

## 11. Testing

- **Parsers:** saved pages compared with expected results. Cases include no size chart, extra measurements, no reviews, sale prices and Japanese text.
- **Queue, against real PostgreSQL:** 20 workers never process a URL twice at once, expired leases are recovered, late saves are rejected, and the cap holds at exactly 300.
- **Whole crawl, against the fake site:** random 500s, timeouts, 429s and a 403 block. Kill a worker mid-crawl, restart, and compare with a clean run.
- **Limit of the fake site:** I write its pages, so it proves the pipeline works, not that the selectors match Adidas. Demo output will be labelled as fake and never mixed with real results.

## 12. Build order

1. **Foundation:** settings, database schema, Docker Compose file and command line. *Done when* the schema loads and `status` runs.
2. **Queue and workers:** claiming, leases, retries, rate limit and cap. *Done when* the queue tests pass.
3. **Fake site and fetchers.** *Done when* a full crawl of the fake site finishes and survives a killed worker.
4. **Parsers:** size chart first, then the remaining fields. *Done when* every field in section 9 has a test.
5. **Export:** workbook and coverage report. *Done when* the numbers in the workbook match the database.
6. **Real site, once access is settled:** match the parsers to real pages, crawl 5 products and check every field by hand, then run 200-300. *Done when* the coverage report has no unexplained gaps.
7. **Hand-in:** README with setup, design choices, limits and scaling notes, and an updated `CLAUDE.md`. The confidential PDF stays out of anything published.

## 13. Left out on purpose

- Kafka, Redis and Kubernetes: more to run, with no benefit at 300 products.
- A web dashboard: `crawler status` covers it.
- Scheduled re-crawls and price history: not in the spec, and can be added later.
