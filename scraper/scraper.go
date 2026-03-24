package scraper

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/PuerkitoBio/goquery"
)

var httpClient = &http.Client{
	Timeout: 30 * time.Second,
	CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 10 {
			return errors.New("stopped after 10 redirects")
		}
		return nil
	},
}

var authKeywords = []string{
	"login", "sign in", "sign-in", "تسجيل الدخول", "الدخول",
	"authenticate", "log in", "authorization", "auth", "authentication",
}

// Scrape fetches a product page and returns structured product data.
func Scrape(rawURL string) (*Product, error) {
	doc, html, baseURL, err := fetchPage(rawURL)
	if err != nil {
		return nil, err
	}

	platform := detectPlatform(rawURL, html, doc)

	p := &Product{
		Images:   []string{},
		Videos:   []string{},
		Variants: []Variant{},
	}

	// Shopify has a clean JSON API — try it first
	if platform == "shopify" {
		if sp, apiErr := scrapeShopifyAPI(rawURL); apiErr == nil {
			p = sp
		}
	}

	// Enrich with JSON-LD structured data
	extractJSONLD(doc, baseURL, p)

	// Enrich with Open Graph meta tags
	extractOpenGraph(doc, baseURL, p)

	// Enrich with generic HTML selectors
	extractFromHTML(doc, baseURL, p)

	// Validate before returning
	if err := validate(p, rawURL); err != nil {
		return nil, err
	}

	finalize(p, rawURL, platform)

	return p, nil
}

// ─── Fetch ────────────────────────────────────────────────────────────────────

func fetchPage(rawURL string) (*goquery.Document, string, *url.URL, error) {
	req, err := http.NewRequest(http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, "", nil, fmt.Errorf("invalid URL: %w", err)
	}

	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36")
	req.Header.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,image/avif,image/webp,*/*;q=0.8")
	req.Header.Set("Accept-Language", "en-US,en;q=0.9,ar;q=0.8")
	req.Header.Set("Cache-Control", "no-cache")
	// Do NOT set Accept-Encoding — Go's transport handles gzip automatically
	// and decompresses transparently, avoiding brotli/deflate issues.

	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, "", nil, fmt.Errorf("fetch failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		return nil, "", nil, fmt.Errorf("server returned %d", resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, 10<<20)) // 10 MB cap
	if err != nil {
		return nil, "", nil, err
	}

	doc, err := goquery.NewDocumentFromReader(strings.NewReader(string(body)))
	if err != nil {
		return nil, "", nil, err
	}

	return doc, string(body), resp.Request.URL, nil
}

// ─── Platform detection ───────────────────────────────────────────────────────

func detectPlatform(rawURL, html string, doc *goquery.Document) string {
	if strings.Contains(html, "window.Shopify") ||
		strings.Contains(html, "Shopify.theme") ||
		strings.Contains(rawURL, "myshopify.com") {
		return "shopify"
	}

	if doc.Find("body.woocommerce").Length() > 0 ||
		doc.Find(".woocommerce-product-details__short-description").Length() > 0 {
		return "woocommerce"
	}

	gen, _ := doc.Find(`meta[name="generator"]`).Attr("content")
	gen = strings.ToLower(gen)
	if strings.Contains(gen, "woocommerce") {
		return "woocommerce"
	}
	if strings.Contains(gen, "shopify") {
		return "shopify"
	}

	return "generic"
}

// ─── Shopify JSON API ─────────────────────────────────────────────────────────

type shopifyResponse struct {
	Product struct {
		Title    string `json:"title"`
		BodyHTML string `json:"body_html"`
		Vendor   string `json:"vendor"`
		Variants []struct {
			Title          string `json:"title"`
			Price          string `json:"price"`
			CompareAtPrice string `json:"compare_at_price"`
			SKU            string `json:"sku"`
		} `json:"variants"`
		Images []struct {
			Src string `json:"src"`
		} `json:"images"`
	} `json:"product"`
}

func scrapeShopifyAPI(rawURL string) (*Product, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, err
	}

	path := strings.TrimSuffix(u.Path, "/")
	if !strings.Contains(path, "/products/") {
		return nil, errors.New("not a shopify product path")
	}

	apiURL := fmt.Sprintf("%s://%s%s.json", u.Scheme, u.Host, path)
	req, _ := http.NewRequest(http.MethodGet, apiURL, nil)
	req.Header.Set("User-Agent", "Mozilla/5.0")
	req.Header.Set("Accept", "application/json")

	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("shopify API returned %d", resp.StatusCode)
	}

	var sr shopifyResponse
	if err := json.NewDecoder(resp.Body).Decode(&sr); err != nil {
		return nil, err
	}

	prod := sr.Product
	if prod.Title == "" {
		return nil, errors.New("empty shopify product")
	}

	p := &Product{
		Name:          prod.Title,
		Description:   stripHTML(prod.BodyHTML),
		BrandIdentity: prod.Vendor,
		Images:        []string{},
		Videos:        []string{},
		Variants:      []Variant{},
		Currency:      "USD",
	}

	for _, img := range prod.Images {
		if img.Src != "" {
			p.Images = appendUnique(p.Images, img.Src)
		}
	}

	for _, v := range prod.Variants {
		price := parsePrice(v.Price)
		cmp := parsePrice(v.CompareAtPrice)

		if p.Price == nil && price != nil {
			p.Price = price
			if cmp != nil && *cmp > *price {
				p.OriginalPrice = cmp
			}
		}
		if p.SKU == "" && v.SKU != "" {
			p.SKU = v.SKU
		}
		if v.Title != "Default Title" {
			p.Variants = append(p.Variants, Variant{
				Name:  "variant",
				Value: v.Title,
				Price: price,
				SKU:   v.SKU,
			})
		}
	}

	return p, nil
}

// ─── JSON-LD ──────────────────────────────────────────────────────────────────

type jsonLD struct {
	Type        interface{}       `json:"@type"`
	Name        string            `json:"name"`
	Description string            `json:"description"`
	SKU         string            `json:"sku"`
	Brand       json.RawMessage   `json:"brand"`
	Image       json.RawMessage   `json:"image"`
	Offers      json.RawMessage   `json:"offers"`
	Graph       []json.RawMessage `json:"@graph"`
}

type jsonLDOffer struct {
	Type          string      `json:"@type"`
	Price         interface{} `json:"price"`
	PriceCurrency string      `json:"priceCurrency"`
	LowPrice      interface{} `json:"lowPrice"`
}

func extractJSONLD(doc *goquery.Document, base *url.URL, p *Product) {
	doc.Find(`script[type="application/ld+json"]`).Each(func(_ int, s *goquery.Selection) {
		text := strings.TrimSpace(s.Text())
		if text == "" {
			return
		}

		var ld jsonLD
		if err := json.Unmarshal([]byte(text), &ld); err != nil {
			return
		}

		if len(ld.Graph) > 0 {
			for _, raw := range ld.Graph {
				var item jsonLD
				if json.Unmarshal(raw, &item) == nil {
					applyJSONLDProduct(item, base, p)
				}
			}
			return
		}

		applyJSONLDProduct(ld, base, p)
	})
}

func ldType(t interface{}) string {
	switch v := t.(type) {
	case string:
		return strings.ToLower(v)
	case []interface{}:
		for _, x := range v {
			if s, ok := x.(string); ok {
				return strings.ToLower(s)
			}
		}
	}
	return ""
}

func applyJSONLDProduct(ld jsonLD, base *url.URL, p *Product) {
	typ := ldType(ld.Type)
	if !strings.Contains(typ, "product") {
		return
	}

	if p.Name == "" && ld.Name != "" {
		p.Name = ld.Name
	}
	if p.Description == "" && ld.Description != "" {
		p.Description = ld.Description
	}
	if p.SKU == "" && ld.SKU != "" {
		p.SKU = ld.SKU
	}

	// Brand: can be object {"name":"..."} or plain string
	if p.BrandIdentity == "" && len(ld.Brand) > 0 {
		var obj struct{ Name string `json:"name"` }
		var str string
		if json.Unmarshal(ld.Brand, &obj) == nil && obj.Name != "" {
			p.BrandIdentity = obj.Name
		} else if json.Unmarshal(ld.Brand, &str) == nil && str != "" {
			p.BrandIdentity = str
		}
	}

	// Image: string | []string | {url} | {contentUrl: string|[]string}
	if len(ld.Image) > 0 {
		var s string
		var arr []string
		var obj struct {
			URL        string          `json:"url"`
			ContentURL json.RawMessage `json:"contentUrl"`
		}
		addURL := func(u string) {
			if r := resolveURL(base, u); r != "" {
				p.Images = appendUnique(p.Images, r)
			}
		}
		switch {
		case json.Unmarshal(ld.Image, &s) == nil && s != "":
			addURL(s)
		case json.Unmarshal(ld.Image, &arr) == nil && len(arr) > 0:
			for _, img := range arr {
				addURL(img)
			}
		case json.Unmarshal(ld.Image, &obj) == nil:
			if obj.URL != "" {
				addURL(obj.URL)
			}
			// contentUrl can be a string or []string (e.g. Jumia)
			if len(obj.ContentURL) > 0 {
				var cu string
				var cus []string
				if json.Unmarshal(obj.ContentURL, &cu) == nil && cu != "" {
					addURL(cu)
				} else if json.Unmarshal(obj.ContentURL, &cus) == nil {
					for _, u := range cus {
						addURL(u)
					}
				}
			}
		}
	}

	// Offers: single or array
	if len(ld.Offers) > 0 {
		var single jsonLDOffer
		var many []jsonLDOffer
		if json.Unmarshal(ld.Offers, &single) == nil && single.Type != "" {
			applyOffer(single, p)
		} else if json.Unmarshal(ld.Offers, &many) == nil && len(many) > 0 {
			applyOffer(many[0], p)
		}
	}
}

func applyOffer(o jsonLDOffer, p *Product) {
	if p.Currency == "" && o.PriceCurrency != "" {
		p.Currency = o.PriceCurrency
	}

	if p.Price != nil {
		return
	}

	parseRaw := func(v interface{}) *float64 {
		switch x := v.(type) {
		case float64:
			if x > 0 {
				return &x
			}
		case string:
			return parsePrice(x)
		}
		return nil
	}

	if f := parseRaw(o.Price); f != nil {
		p.Price = f
	} else if f := parseRaw(o.LowPrice); f != nil {
		p.Price = f
	}
}

// ─── Open Graph ───────────────────────────────────────────────────────────────

func extractOpenGraph(doc *goquery.Document, base *url.URL, p *Product) {
	doc.Find("meta[property], meta[name]").Each(func(_ int, s *goquery.Selection) {
		prop, _ := s.Attr("property")
		if prop == "" {
			prop, _ = s.Attr("name")
		}
		content, _ := s.Attr("content")
		if content == "" {
			return
		}

		switch prop {
		case "og:title":
			if p.Name == "" {
				p.Name = content
			}
		case "og:description":
			if p.Description == "" {
				p.Description = content
			}
		case "og:image", "og:image:url", "og:image:secure_url":
			if r := resolveURL(base, content); r != "" {
				p.Images = appendUnique(p.Images, r)
			}
		case "product:price:amount":
			if p.Price == nil {
				p.Price = parsePrice(content)
			}
		case "product:price:currency":
			if p.Currency == "" {
				p.Currency = content
			}
		case "product:original_price:amount":
			if p.OriginalPrice == nil {
				p.OriginalPrice = parsePrice(content)
			}
		}
	})
}

// ─── HTML extraction ──────────────────────────────────────────────────────────

func extractFromHTML(doc *goquery.Document, base *url.URL, p *Product) {
	// Name
	if p.Name == "" {
		for _, sel := range []string{
			`[itemprop="name"]`,
			`h1.product-title`, `h1.product_title`, `h1.productView-title`,
			`h1#productTitle`, `.product-name h1`, `.product__title`, `h1.entry-title`, `h1`,
		} {
			if text := collapseSpace(doc.Find(sel).First().Text()); text != "" {
				p.Name = text
				break
			}
		}
	}

	// Description
	if p.Description == "" {
		for _, sel := range []string{
			`[itemprop="description"]`,
			`.product-description`, `.product__description`,
			`.woocommerce-product-details__short-description`,
			`.productView-description`, `.product-single__description`,
			`#productDescription p`, `#product_description + p`,
			`article.product_page p`,
		} {
			text := collapseSpace(doc.Find(sel).First().Text())
			if len(text) > 20 {
				p.Description = text
				break
			}
		}
	}

	// Price — specific selectors first, then broad class-name scan as fallback
	if p.Price == nil {
		for _, sel := range []string{
			`[itemprop="price"]`, `[data-product-price]`,
			`.woocommerce-Price-amount`, `.price--main`,
			`.product__price`, `.product-price`,
			`#priceblock_ourprice`, `#priceblock_dealprice`,
			`.a-price .a-offscreen`, `.price .amount`, `.current-price`, `.sale-price`,
		} {
			node := doc.Find(sel).First()
			if node.Length() == 0 {
				continue
			}
			if c, ok := node.Attr("content"); ok {
				if f := parsePrice(c); f != nil {
					p.Price = f
					break
				}
			}
			if c, ok := node.Attr("data-product-price"); ok {
				if f := parsePrice(c); f != nil {
					p.Price = f
					break
				}
			}
			if f := parsePrice(node.Text()); f != nil {
				p.Price = f
				break
			}
		}
	}
	// Broad fallback: any element whose class contains "price"
	if p.Price == nil {
		doc.Find(`[class*="price"]`).Each(func(_ int, s *goquery.Selection) {
			if p.Price != nil {
				return
			}
			// Skip containers that hold multiple prices (they'll have children)
			if s.Children().Length() > 2 {
				return
			}
			text := collapseSpace(s.Text())
			if f := parsePrice(text); f != nil {
				p.Price = f
				if p.Currency == "" {
					p.Currency = guessCurrency(text)
				}
			}
		})
	}

	// Original / compare price
	if p.OriginalPrice == nil {
		for _, sel := range []string{
			`.price--compare`, `.compare-price`, `del .woocommerce-Price-amount`,
			`s.price`, `.was-price`, `.original-price`,
		} {
			text := doc.Find(sel).First().Text()
			if f := parsePrice(text); f != nil && (p.Price == nil || *f > *p.Price) {
				p.OriginalPrice = f
				break
			}
		}
	}

	// Currency
	if p.Currency == "" {
		doc.Find(`[itemprop="priceCurrency"]`).First().Each(func(_ int, s *goquery.Selection) {
			if c, ok := s.Attr("content"); ok && c != "" {
				p.Currency = c
			}
		})
	}
	if p.Currency == "" {
		priceText := doc.Find(`[class*="price"]`).First().Text()
		p.Currency = guessCurrency(priceText)
	}

	// SKU
	if p.SKU == "" {
		for _, sel := range []string{
			`[itemprop="sku"]`, `.product-meta__sku-number`, `[data-sku]`,
		} {
			if text := collapseSpace(doc.Find(sel).First().Text()); text != "" {
				p.SKU = text
				break
			}
		}
	}

	// Images — specific selectors first
	imgAttrs := []string{"data-zoom-image", "data-src", "data-large_image", "src"}
	collectImgs := func(sel string) {
		doc.Find(sel).Each(func(_ int, s *goquery.Selection) {
			for _, attr := range imgAttrs {
				if src, ok := s.Attr(attr); ok && src != "" && !strings.HasPrefix(src, "data:") {
					if r := resolveURL(base, src); r != "" {
						p.Images = appendUnique(p.Images, r)
					}
					break
				}
			}
		})
	}

	for _, sel := range []string{
		`[itemprop="image"]`,
		`.product__media img`, `.product-images img`,
		`.woocommerce-product-gallery__image img`,
		`.product-image-main img`, `.product-single__photo img`,
		`.productView-image--default img`,
		`#imageBlock img`,
	} {
		collectImgs(sel)
	}

	// Broad fallback: any img inside a product-like container
	if len(p.Images) == 0 {
		for _, sel := range []string{
			`article img`, `[class*="product"] img`, `[id*="product"] img`,
			`.thumbnail img`, `img[src*="product"]`, `img[src*="media"]`,
		} {
			collectImgs(sel)
			if len(p.Images) > 0 {
				break
			}
		}
	}

	// Videos
	doc.Find(`video source, [itemprop="video"] source`).Each(func(_ int, s *goquery.Selection) {
		if src, ok := s.Attr("src"); ok {
			if r := resolveURL(base, src); r != "" {
				p.Videos = appendUnique(p.Videos, r)
			}
		}
	})
}

// ─── Validation ───────────────────────────────────────────────────────────────

func validate(p *Product, rawURL string) error {
	if p.Name == "" {
		return errors.New("could not extract product name from the URL")
	}

	nameLower := strings.ToLower(p.Name)
	for _, kw := range authKeywords {
		if strings.Contains(nameLower, strings.ToLower(kw)) {
			return errors.New("this URL appears to require authentication")
		}
	}

	// Name looks like the homepage / domain name with no product signals
	if u, err := url.Parse(rawURL); err == nil {
		parts := strings.Split(u.Hostname(), ".")
		if len(parts) >= 2 {
			domain := parts[len(parts)-2]
			if domain != "" && len(p.Name) < 50 &&
				strings.Contains(strings.ToLower(p.Name), domain) &&
				len(p.Images) == 0 && p.Price == nil {
				return errors.New("this URL does not appear to be a valid product page or requires authentication")
			}
		}
	}

	if len(p.Images) == 0 && p.Price == nil && len(p.Variants) == 0 &&
		len(p.Description) < 50 {
		return errors.New("could not extract sufficient product information from the URL")
	}

	return nil
}

// ─── Finalize ─────────────────────────────────────────────────────────────────

func finalize(p *Product, rawURL, platform string) {
	p.SourceURL = rawURL
	p.Platform = platform

	if p.Currency == "" {
		p.Currency = "USD"
	}

	// Compute discount
	if p.OriginalPrice != nil && p.Price != nil && *p.OriginalPrice > *p.Price {
		p.HasDiscount = true
		p.DiscountPrice = p.Price
		pct := math.Round((*p.OriginalPrice-*p.Price) / *p.OriginalPrice * 100)
		p.DiscountPercentage = &pct
	}

	// Deduplicate images
	seen := map[string]bool{}
	imgs := make([]string, 0, len(p.Images))
	for _, img := range p.Images {
		if !seen[img] {
			seen[img] = true
			imgs = append(imgs, img)
		}
	}
	p.Images = imgs

	if p.Images == nil {
		p.Images = []string{}
	}
	if p.Videos == nil {
		p.Videos = []string{}
	}
	if p.Variants == nil {
		p.Variants = []Variant{}
	}

	p.ImagesCount = len(p.Images)
	p.VideosCount = len(p.Videos)
	p.VariantsCount = len(p.Variants)
}

// ─── Helpers ──────────────────────────────────────────────────────────────────

var (
	nonNumericRe  = regexp.MustCompile(`[^\d.,]`)
	spaceRe       = regexp.MustCompile(`\s+`)
	htmlTagRe     = regexp.MustCompile(`<[^>]+>`)
)

func parsePrice(s string) *float64 {
	s = strings.TrimSpace(s)
	s = nonNumericRe.ReplaceAllString(s, "")
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}

	lastComma := strings.LastIndex(s, ",")
	lastDot := strings.LastIndex(s, ".")

	var normalized string
	if lastComma > lastDot {
		// EU format: 1.234,56 — comma is decimal separator
		normalized = strings.ReplaceAll(s, ".", "")
		normalized = strings.Replace(normalized, ",", ".", 1)
	} else {
		// US format: 1,234.56 — dot is decimal separator
		normalized = strings.ReplaceAll(s, ",", "")
	}

	f, err := strconv.ParseFloat(normalized, 64)
	if err != nil || f <= 0 {
		return nil
	}
	return &f
}

func guessCurrency(text string) string {
	symbols := map[string]string{
		"$": "USD", "€": "EUR", "£": "GBP", "¥": "JPY",
		"₩": "KRW", "₹": "INR", "₽": "RUB",
		"EGP": "EGP", "ج.م": "EGP", "﷼": "EGP",
		"SAR": "SAR", "AED": "AED",
	}
	for sym, code := range symbols {
		if strings.Contains(text, sym) {
			return code
		}
	}
	return ""
}

func resolveURL(base *url.URL, ref string) string {
	ref = strings.TrimSpace(ref)
	if ref == "" || base == nil {
		return ref
	}
	refURL, err := url.Parse(ref)
	if err != nil {
		return ""
	}
	return base.ResolveReference(refURL).String()
}

func appendUnique(slice []string, item string) []string {
	for _, v := range slice {
		if v == item {
			return slice
		}
	}
	return append(slice, item)
}

func collapseSpace(s string) string {
	return strings.TrimSpace(spaceRe.ReplaceAllString(s, " "))
}

func stripHTML(s string) string {
	return collapseSpace(htmlTagRe.ReplaceAllString(s, " "))
}
