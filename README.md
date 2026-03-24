# Go Product Scraper

An HTTP service that scrapes product data from any e-commerce URL and returns structured JSON.

Supports **Shopify**, **WooCommerce**, **Jumia**, **Amazon**, and generic product pages via JSON-LD, Open Graph, and HTML selectors.

---

## Project Structure

```
scrapper/
├── main.go               # HTTP server, routing, logging
├── scraper/
│   ├── scraper.go        # Scraping logic (fetch, extract, validate)
│   └── models.go         # Product and Variant types
├── scraper.log           # Auto-generated log file
├── go.mod
└── go.sum
```

---

## Requirements

- Go 1.21+

---

## Installation

```bash
git clone <your-repo>
cd scrapper
go mod tidy
```

---

## Running

```bash
# Development
go run .

# Production (build binary first)
go build -o scrapper
./scrapper
```

Server starts on **port 8080**.

---

## API

### `GET /scrape?url=<product-url>`

Best for simple URLs without query parameters.

```bash
curl "http://localhost:8080/scrape?url=https://www.jumia.com.eg/some-product.html"
```

### `POST /scrape`

**Recommended** — handles URLs that contain `&` query parameters (e.g. Amazon).

```bash
curl -X POST http://localhost:8080/scrape \
  -H "Content-Type: application/json" \
  -d '{"url": "https://www.amazon.eg/product/dp/B0BMN7DFRR?th=1&psc=1"}'
```

---

## Response

### Success `200`

```json
{
  "name": "Plain Oversize Women's Shirt Tunic",
  "description": "Color: Bright Green. Main Fabric: 100% Cotton...",
  "brand_identity": "LC Waikiki",
  "price": 679,
  "original_price": 850,
  "discount_price": 679,
  "has_discount": true,
  "discount_percentage": 20,
  "currency": "EGP",
  "sku": "ABC123",
  "images": [
    "https://eg.jumia.is/unsafe/fit-in/680x680/.../1.jpg",
    "https://eg.jumia.is/unsafe/fit-in/680x680/.../2.jpg"
  ],
  "videos": [],
  "variants": [
    { "name": "variant", "value": "S / Red", "price": 679 }
  ],
  "images_count": 2,
  "videos_count": 0,
  "variants_count": 1,
  "source_url": "https://www.jumia.com.eg/...",
  "platform": "generic"
}
```

### Error `422`

```json
{
  "error": "could not extract product name from the URL"
}
```

### Possible error messages

| Error | Cause |
|-------|-------|
| `url is required` | No URL provided |
| `could not extract product name from the URL` | Page has no detectable product title |
| `this URL appears to require authentication` | Login/auth page detected |
| `this URL does not appear to be a valid product page` | Homepage or non-product page |
| `could not extract sufficient product information` | Too little data found |
| `server returned 403` | Site is blocking the scraper |

---

## Logging

Every request is logged to both the **terminal** and **`scraper.log`**:

```
[OK]    url=https://... duration=1.243s
[ERROR] url=https://... duration=0.5s error=server returned 403
```

Watch live:
```bash
tail -f scraper.log
```

---

## Deployment

### systemd service

```bash
sudo nano /etc/systemd/system/scrapper.service
```

```ini
[Unit]
Description=Product Scraper
After=network.target

[Service]
Type=simple
User=ubuntu
WorkingDirectory=/home/ubuntu/scrapper
ExecStart=/home/ubuntu/scrapper/scrapper
Restart=on-failure
RestartSec=5

[Install]
WantedBy=multi-user.target
```

```bash
sudo systemctl daemon-reload
sudo systemctl enable scrapper
sudo systemctl start scrapper
```

### Nginx reverse proxy

```nginx
server {
    listen 80;
    server_name your-domain.com;

    location / {
        proxy_pass http://127.0.0.1:8080;
        proxy_set_header Host $host;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_read_timeout 60s;
    }
}
```

### SSL

```bash
sudo certbot --nginx -d your-domain.com
```

---

## Platform Detection

| Platform | Detection method | Data source |
|----------|-----------------|-------------|
| Shopify | `window.Shopify` in HTML | JSON API (`/products/<handle>.json`) |
| WooCommerce | Body class / meta generator | JSON-LD + HTML selectors |
| Generic | Fallback | JSON-LD → Open Graph → HTML selectors |
