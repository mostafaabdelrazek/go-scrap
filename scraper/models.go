package scraper

// Product holds all extracted data from a product page.
type Product struct {
	Name               string    `json:"name"`
	Description        string    `json:"description"`
	BrandIdentity      string    `json:"brand_identity,omitempty"`
	Price              *float64  `json:"price"`
	OriginalPrice      *float64  `json:"original_price,omitempty"`
	DiscountPrice      *float64  `json:"discount_price,omitempty"`
	HasDiscount        bool      `json:"has_discount"`
	DiscountPercentage *float64  `json:"discount_percentage,omitempty"`
	Currency           string    `json:"currency"`
	SKU                string    `json:"sku,omitempty"`
	Images             []string  `json:"images"`
	Videos             []string  `json:"videos"`
	Variants           []Variant `json:"variants"`
	ImagesCount        int       `json:"images_count"`
	VideosCount        int       `json:"videos_count"`
	VariantsCount      int       `json:"variants_count"`
	SourceURL          string    `json:"source_url"`
	Platform           string    `json:"platform"`
}

// Variant represents a product option (e.g. size, color).
type Variant struct {
	Name  string   `json:"name"`
	Value string   `json:"value"`
	Price *float64 `json:"price,omitempty"`
	SKU   string   `json:"sku,omitempty"`
}
