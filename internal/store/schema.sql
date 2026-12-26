-- Database tables. store.Open runs this file on every start, so each statement
-- must be safe to repeat. IF NOT EXISTS never changes a table that already
-- exists: after editing a table here, recreate the database or ALTER it by hand.

-- ---------------------------------------------------------------- crawl queue

-- One row per website. Every worker shares it, so the speed limit and pauses
-- apply to the whole crawl, not to each worker separately.
CREATE TABLE IF NOT EXISTS sites (
    host               text PRIMARY KEY,
    request_interval   interval    NOT NULL DEFAULT '2 seconds' CHECK (request_interval > '0'),
    next_request_at    timestamptz NOT NULL DEFAULT now(),
    paused_until       timestamptz,
    consecutive_blocks integer     NOT NULL DEFAULT 0 CHECK (consecutive_blocks >= 0)
);

-- A single row counting the products claimed so far. Updating it locks it, so
-- workers take slots one at a time and can't go over the product limit.
CREATE TABLE IF NOT EXISTS crawl_state (
    only_row           boolean PRIMARY KEY DEFAULT true CHECK (only_row),
    product_slots_used integer NOT NULL DEFAULT 0 CHECK (product_slots_used >= 0)
);
INSERT INTO crawl_state DEFAULT VALUES ON CONFLICT DO NOTHING;

-- Every URL found, and how far it has got.
CREATE TABLE IF NOT EXISTS urls (
    id               bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    url              text        NOT NULL UNIQUE, -- normalized
    host             text        NOT NULL REFERENCES sites,
    kind             text        NOT NULL CHECK (kind IN ('listing', 'product', 'reviews')),
    product_no       text,                        -- empty only for listings
    priority         smallint    NOT NULL,        -- lowest number first
    status           text        NOT NULL DEFAULT 'queued'
                     CHECK (status IN ('queued', 'working', 'done', 'skipped', 'failed')),
    attempts         integer     NOT NULL DEFAULT 0 CHECK (attempts >= 0),
    next_attempt_at  timestamptz NOT NULL DEFAULT now(),
    lease_token      uuid,                        -- which claim owns this URL
    lease_until      timestamptz,                 -- after this, others may take it
    has_product_slot boolean     NOT NULL DEFAULT false,
    last_error       text,
    found_on         bigint      REFERENCES urls ON DELETE SET NULL,
    created_at       timestamptz NOT NULL DEFAULT now(),
    finished_at      timestamptz,

    CONSTRAINT urls_product_no_present CHECK (kind = 'listing' OR product_no IS NOT NULL),
    CONSTRAINT urls_slot_is_product    CHECK (kind = 'product' OR NOT has_product_slot),
    -- A URL has a lease exactly while a worker holds it.
    CONSTRAINT urls_lease_when_working CHECK (
        (status = 'working') = (lease_token IS NOT NULL)
        AND (lease_token IS NULL) = (lease_until IS NULL))
);

-- Finds the next URL to claim without reading the finished ones.
CREATE INDEX IF NOT EXISTS urls_claimable ON urls (priority, id)
    WHERE status IN ('queued', 'working');

-- Two different links to the same product still mean one crawl of it.
CREATE UNIQUE INDEX IF NOT EXISTS urls_one_per_product ON urls (product_no)
    WHERE kind = 'product';

-- The raw page, kept so that fixing a parser never needs a second request.
CREATE TABLE IF NOT EXISTS pages (
    url_id      bigint      PRIMARY KEY REFERENCES urls ON DELETE CASCADE,
    status_code integer     NOT NULL,
    final_url   text        NOT NULL, -- after redirects
    body_gzip   bytea       NOT NULL,
    fetched_at  timestamptz NOT NULL DEFAULT now()
);

-- --------------------------------------------------------------- product data
-- NULL means the page didn't show the value. Arrays keep the page's order.

CREATE TABLE IF NOT EXISTS products (
    product_no          text PRIMARY KEY,
    url                 text NOT NULL,
    name                text NOT NULL,
    category            text,
    breadcrumb          text[] NOT NULL DEFAULT '{}',
    price_text          text,          -- as shown, including tax or sale labels
    price_yen           integer CHECK (price_yen >= 0),
    image_urls          text[] NOT NULL DEFAULT '{}',
    available_sizes     text[] NOT NULL DEFAULT '{}',
    size_sense          text,          -- the small-to-large fit slider
    description_title   text,
    description         text,
    description_bullets text[] NOT NULL DEFAULT '{}',
    keywords            text[] NOT NULL DEFAULT '{}',
    rating              numeric(3, 2) CHECK (rating BETWEEN 0 AND 5),
    review_count        integer       CHECK (review_count >= 0),
    recommended_percent numeric(5, 2) CHECK (recommended_percent BETWEEN 0 AND 100),
    fit_rating          numeric(3, 2) CHECK (fit_rating BETWEEN 0 AND 5),
    length_rating       numeric(3, 2) CHECK (length_rating BETWEEN 0 AND 5),
    quality_rating      numeric(3, 2) CHECK (quality_rating BETWEEN 0 AND 5),
    comfort_rating      numeric(3, 2) CHECK (comfort_rating BETWEEN 0 AND 5),
    saved_at            timestamptz NOT NULL DEFAULT now()
);

-- One row per cell of the size chart. Measurements are rows, not columns,
-- because each product has its own set of them.
CREATE TABLE IF NOT EXISTS size_measurements (
    product_no        text    NOT NULL REFERENCES products ON DELETE CASCADE,
    measurement_order integer NOT NULL, -- row position in the chart
    size_order        integer NOT NULL, -- column position in the chart
    measurement       text    NOT NULL, -- e.g. chest, back length
    size              text    NOT NULL, -- e.g. M, O (XL)
    value_text        text    NOT NULL, -- as shown, e.g. 82.5cm
    value             numeric,          -- NULL if the text isn't a single number
    unit              text,
    PRIMARY KEY (product_no, measurement_order, size_order)
);

CREATE TABLE IF NOT EXISTS coordinated_products (
    product_no             text    NOT NULL REFERENCES products ON DELETE CASCADE,
    position               integer NOT NULL,
    -- Not a foreign key: these products are recorded but not crawled.
    coordinated_product_no text,
    name                   text,
    price_text             text,
    price_yen              integer CHECK (price_yen >= 0),
    image_url              text,
    url                    text,
    PRIMARY KEY (product_no, position)
);

CREATE TABLE IF NOT EXISTS special_functions (
    product_no  text    NOT NULL REFERENCES products ON DELETE CASCADE,
    position    integer NOT NULL,
    name        text    NOT NULL,
    description text,
    PRIMARY KEY (product_no, position)
);

CREATE TABLE IF NOT EXISTS reviews (
    product_no  text NOT NULL REFERENCES products ON DELETE CASCADE,
    review_id   text NOT NULL, -- the site's ID, or a hash of the review if it has none
    review_date date,
    rating      numeric(3, 2) CHECK (rating BETWEEN 0 AND 5),
    title       text,
    body        text,
    reviewer_id text,
    PRIMARY KEY (product_no, review_id)
);
