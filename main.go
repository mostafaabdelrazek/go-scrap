package main

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"time"

	"scrapper/scraper"
)

type scrapeRequest struct {
	URL string `json:"url"`
}

type errorResponse struct {
	Error string `json:"error"`
}

var fileLogger *log.Logger

func main() {
	f, err := os.OpenFile("scraper.log", os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644)
	if err != nil {
		log.Fatalf("failed to open log file: %v", err)
	}
	defer f.Close()

	fileLogger = log.New(f, "", log.LstdFlags)

	http.HandleFunc("/scrape", handleScrape)
	log.Println("Product scraper listening on :8080")
	log.Fatal(http.ListenAndServe(":8080", nil))
}

func handleScrape(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	var rawURL string

	switch r.Method {
	case http.MethodGet:
		rawURL = r.URL.Query().Get("url")
	case http.MethodPost:
		var req scrapeRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			json.NewEncoder(w).Encode(errorResponse{"invalid JSON body"})
			return
		}
		rawURL = req.URL
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
		json.NewEncoder(w).Encode(errorResponse{"use GET or POST"})
		return
	}

	if rawURL == "" {
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(errorResponse{"url is required"})
		return
	}

	start := time.Now()
	product, err := scraper.Scrape(rawURL)
	elapsed := time.Since(start)

	if err != nil {
		msg := fmt.Sprintf("[ERROR] url=%s duration=%s error=%s", rawURL, elapsed, err.Error())
		log.Println(msg)
		fileLogger.Println(msg)

		w.WriteHeader(http.StatusUnprocessableEntity)
		json.NewEncoder(w).Encode(errorResponse{err.Error()})
		return
	}

	data, _ := json.MarshalIndent(product, "", "  ")

	msg := fmt.Sprintf("[OK] url=%s duration=%s\n%s", rawURL, elapsed, string(data))
	log.Println(msg)
	fileLogger.Println(msg)

	w.Write(data)
}
