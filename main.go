package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
)

const (
	dohEndpoint = "https://cloudflare-dns.com/dns-query"
	dnsTypeA    = 1
	dnsTypeAAAA = 28
	filePerm    = 0o644
)

type DNSResponse struct {
	Status int         `json:"Status"`
	Answer []DNSRecord `json:"Answer"`
	Error  string      `json:"error,omitempty"`
}

type DNSRecord struct {
	Name string `json:"name"`
	Type int    `json:"type"`
	Data string `json:"data"`
}

func queryDoH(hostname string, recordType string) ([]string, error) {
	params := url.Values{}
	params.Set("name", hostname)
	params.Set("type", recordType)

	reqURL := dohEndpoint + "?" + params.Encode()

	req, err := http.NewRequest("GET", reqURL, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}
	req.Header.Set("Accept", "application/dns-json")

	client := &http.Client{}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to execute request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("DNS query failed with status code: %d", resp.StatusCode)
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read response body: %w", err)
	}

	var dnsResp DNSResponse
	if err := json.Unmarshal(body, &dnsResp); err != nil {
		return nil, fmt.Errorf("failed to unmarshal DNS response: %w", err)
	}

	if dnsResp.Error != "" {
		return nil, fmt.Errorf("DNS query error: %s", dnsResp.Error)
	}

	if dnsResp.Status != 0 {
		return nil, fmt.Errorf("DNS query returned status code: %d", dnsResp.Status)
	}

	var ips []string
	for _, record := range dnsResp.Answer {
		if record.Type == dnsTypeA || record.Type == dnsTypeAAAA {
			ips = append(ips, record.Data)
		}
	}

	return ips, nil
}

func parseHostnames(serversContent string) []string {
	var hostnames []string
	for _, line := range strings.Split(serversContent, "\n") {
		_, after, found := strings.Cut(line, " = ")
		if !found {
			continue
		}

		segments := strings.SplitN(after, ", ", 3)
		if len(segments) < 2 {
			continue
		}
		hostnames = append(hostnames, segments[1])
	}
	return hostnames
}

func isIPv4(ip string) bool {
	return !strings.Contains(ip, ":")
}

func queryHostname(hostname string, recordType string) []string {
	ips, err := queryDoH(hostname, recordType)
	if err != nil {
		log.Printf("  Error querying %s records for %s: %v", recordType, hostname, err)
		return nil
	}
	return ips
}

type queryResult struct {
	index    int
	hostname string
	ip       string
}

func queryHostnameParallel(index int, hostname string, results chan<- queryResult, wg *sync.WaitGroup, progress *atomic.Int64, total int) {
	defer wg.Done()

	var wgLocal sync.WaitGroup
	wgLocal.Add(2)

	go func() {
		defer wgLocal.Done()
		aRecords := queryHostname(hostname, "A")
		for _, ip := range aRecords {
			results <- queryResult{index: index, hostname: hostname, ip: ip}
		}
		completed := progress.Add(1)
		log.Printf("[%d/%d] Completed %s (A)", completed, total, hostname)
	}()

	go func() {
		defer wgLocal.Done()
		aaaaRecords := queryHostname(hostname, "AAAA")
		for _, ip := range aaaaRecords {
			results <- queryResult{index: index, hostname: hostname, ip: ip}
		}
		completed := progress.Add(1)
		log.Printf("[%d/%d] Completed %s (AAAA)", completed, total, hostname)
	}()

	wgLocal.Wait()
}

func main() {
	inputFile := flag.String("i", "servers.txt", "Input file containing server configurations")
	outputFile := flag.String("o", "hosts.txt", "Output file for DNS resolution results")
	flag.Parse()

	log.Printf("Reading %s...", *inputFile)
	serversContent, err := os.ReadFile(*inputFile)
	if err != nil {
		log.Fatalf("Failed to read %s: %v", *inputFile, err)
	}

	log.Printf("Parsing hostnames from %s...", *inputFile)
	hostnames := parseHostnames(string(serversContent))
	log.Printf("Found %d hostnames to query", len(hostnames))

	log.Println("Starting parallel DNS queries via Cloudflare DoH...")

	resultsChan := make(chan queryResult, len(hostnames)*2)
	var wg sync.WaitGroup
	var progress atomic.Int64
	totalQueries := len(hostnames) * 2

	for i, hostname := range hostnames {
		wg.Add(1)
		go queryHostnameParallel(i, hostname, resultsChan, &wg, &progress, totalQueries)
	}

	go func() {
		wg.Wait()
		close(resultsChan)
	}()

	var results []queryResult
	for result := range resultsChan {
		results = append(results, result)
	}

	// Sort by index to maintain input order, then by IP type (A before AAAA)
	sort.Slice(results, func(i, j int) bool {
		if results[i].index != results[j].index {
			return results[i].index < results[j].index
		}
		// Within same hostname, prefer IPv4 (A) before IPv6 (AAAA)
		return isIPv4(results[i].ip) && !isIPv4(results[j].ip)
	})

	var outputLines []string
	for _, result := range results {
		outputLines = append(outputLines, fmt.Sprintf("%s = %s", result.hostname, result.ip))
	}
	results = nil // Free memory

	log.Printf("Writing results to %s...", *outputFile)
	output := strings.Join(outputLines, "\n")
	if err := os.WriteFile(*outputFile, []byte(output), filePerm); err != nil {
		log.Fatalf("Failed to write %s: %v", *outputFile, err)
	}

	log.Printf("Successfully wrote %d entries to %s", len(outputLines), *outputFile)
}
