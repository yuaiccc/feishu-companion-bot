package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"feishu-companion-bot/internal/config"
	"feishu-companion-bot/internal/documents"
	"feishu-companion-bot/internal/memory"
)

func main() {
	pdfPath := flag.String("pdf", "", "local PDF to parse and index")
	query := flag.String("query", "", "optional retrieval query")
	flag.Parse()
	if *pdfPath == "" {
		fmt.Fprintln(os.Stderr, "-pdf is required")
		os.Exit(2)
	}
	cfg := config.Load()
	raw, err := os.ReadFile(*pdfPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if int64(len(raw)) > cfg.DocumentMaxBytes {
		fmt.Fprintln(os.Stderr, "PDF exceeds DOCUMENT_MAX_MB")
		os.Exit(1)
	}
	service, err := documents.NewService(documents.Config{
		StorageDir: cfg.DocumentStorageDir, MinerUCommand: cfg.MinerUCommand,
		Backend: cfg.MinerUBackend, ModelSource: cfg.MinerUModelSource,
		Timeout: cfg.DocumentParseTimeout, ChunkChars: cfg.DocumentChunkChars,
		Overlap:          cfg.DocumentChunkOverlap,
		RetrievalBackend: cfg.DocumentRetrievalBackend,
		LightRAGBaseURL:  cfg.LightRAGBaseURL, LightRAGAPIKey: cfg.LightRAGAPIKey,
		LightRAGQueryMode: cfg.LightRAGQueryMode, LightRAGTimeout: cfg.LightRAGTimeout,
		LightRAGIngestTimeout: cfg.LightRAGIngestTimeout,
		FallbackLocal:         cfg.LightRAGFallbackLocal,
	}, memory.NewProviderEmbedder(
		cfg.MemoryEmbeddingProvider, cfg.MemoryEmbeddingBaseURL,
		cfg.MemoryEmbeddingAPIKey, cfg.MemoryEmbeddingModel,
		cfg.OllamaBaseURL, cfg.OllamaModel, cfg.MemoryEmbeddingDimension,
	))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	doc, err := service.IngestPDF(context.Background(), filepath.Base(*pdfPath), raw)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Printf("indexed %s: %d chunks\n", doc.FileName, doc.ChunkCount)
	if *query == "" {
		return
	}
	results, err := service.Search(*query, 3)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	for _, result := range results {
		fmt.Printf("%s score=%.3f section=%s\n", result.Citation(), result.Score, result.Section)
	}
}
