package documents

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"feishu-companion-bot/internal/memory"
)

type Config struct {
	StorageDir            string
	MinerUCommand         string
	Backend               string
	ModelSource           string
	Timeout               time.Duration
	ChunkChars            int
	Overlap               int
	RetrievalBackend      string
	LightRAGBaseURL       string
	LightRAGAPIKey        string
	LightRAGQueryMode     string
	LightRAGTimeout       time.Duration
	LightRAGIngestTimeout time.Duration
	FallbackLocal         bool
}

type Document struct {
	ID           string `json:"id"`
	FileName     string `json:"file_name"`
	SourcePath   string `json:"source_path"`
	ParsedAt     int64  `json:"parsed_at"`
	ChunkCount   int    `json:"chunk_count"`
	RemoteSource string `json:"remote_source,omitempty"`
}

type Chunk struct {
	ID         string    `json:"id"`
	DocumentID string    `json:"document_id"`
	FileName   string    `json:"file_name"`
	Section    string    `json:"section"`
	Ordinal    int       `json:"ordinal"`
	Text       string    `json:"text"`
	Embedding  []float32 `json:"embedding"`
}

type SearchResult struct {
	ChunkID  string
	FileName string
	Section  string
	Text     string
	Score    float32
}

func (r SearchResult) Citation() string {
	return fmt.Sprintf("[%s#%s]", r.FileName, r.ChunkID)
}

type indexData struct {
	Documents []Document `json:"documents"`
	Chunks    []Chunk    `json:"chunks"`
}

type Service struct {
	cfg       Config
	embedder  memory.Embedder
	mu        sync.RWMutex
	data      indexData
	indexPath string
	lightRAG  *lightRAGClient
}

func NewService(cfg Config, embedder memory.Embedder) (*Service, error) {
	if strings.TrimSpace(cfg.StorageDir) == "" {
		return nil, fmt.Errorf("empty document storage directory")
	}
	if cfg.ChunkChars <= 0 {
		cfg.ChunkChars = 1200
	}
	if cfg.Overlap < 0 || cfg.Overlap >= cfg.ChunkChars {
		cfg.Overlap = 150
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = 15 * time.Minute
	}
	if cfg.Backend == "" {
		cfg.Backend = "pipeline"
	}
	cfg.RetrievalBackend = strings.ToLower(strings.TrimSpace(cfg.RetrievalBackend))
	if cfg.RetrievalBackend == "" {
		cfg.RetrievalBackend = "local"
	}
	if embedder == nil && (cfg.RetrievalBackend != "lightrag" || cfg.FallbackLocal) {
		return nil, fmt.Errorf("document RAG requires an embedder")
	}
	if err := os.MkdirAll(cfg.StorageDir, 0700); err != nil {
		return nil, fmt.Errorf("create document storage: %w", err)
	}
	for _, subdir := range []string{"originals", "parsed"} {
		if err := os.MkdirAll(filepath.Join(cfg.StorageDir, subdir), 0700); err != nil {
			return nil, fmt.Errorf("create document subdirectory: %w", err)
		}
	}
	s := &Service{
		cfg: cfg, embedder: embedder,
		indexPath: filepath.Join(cfg.StorageDir, "index.json"),
	}
	if cfg.RetrievalBackend == "lightrag" {
		client, err := newLightRAGClient(cfg.LightRAGBaseURL, cfg.LightRAGAPIKey, cfg.LightRAGQueryMode, cfg.LightRAGTimeout)
		if err != nil {
			return nil, err
		}
		s.lightRAG = client
	} else if cfg.RetrievalBackend != "local" {
		return nil, fmt.Errorf("unsupported document retrieval backend %q", cfg.RetrievalBackend)
	}
	if raw, err := os.ReadFile(s.indexPath); err == nil {
		if err := json.Unmarshal(raw, &s.data); err != nil {
			return nil, fmt.Errorf("decode document index: %w", err)
		}
	}
	return s, nil
}

func (s *Service) DocumentCount() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.data.Documents)
}

func (s *Service) IngestPDF(ctx context.Context, fileName string, data []byte) (Document, error) {
	if len(data) < 5 || string(data[:5]) != "%PDF-" {
		return Document{}, fmt.Errorf("only valid PDF files are accepted")
	}
	fileName = safePDFName(fileName)
	sum := sha256.Sum256(data)
	documentID := hex.EncodeToString(sum[:8])

	s.mu.RLock()
	for _, existing := range s.data.Documents {
		if existing.ID == documentID {
			s.mu.RUnlock()
			if s.lightRAG != nil && existing.RemoteSource == "" {
				markdownPath, markdownErr := largestMarkdown(filepath.Join(s.cfg.StorageDir, "parsed", documentID))
				if markdownErr != nil {
					return Document{}, fmt.Errorf("find parsed Markdown for LightRAG sync: %w", markdownErr)
				}
				raw, readErr := os.ReadFile(markdownPath)
				if readErr != nil {
					return Document{}, fmt.Errorf("read parsed Markdown for LightRAG sync: %w", readErr)
				}
				remoteSource, remoteErr := s.indexWithLightRAG(ctx, documentID, existing.FileName, string(raw))
				if remoteErr != nil {
					if !s.cfg.FallbackLocal {
						return Document{}, remoteErr
					}
					return existing, nil
				}
				s.mu.Lock()
				for i := range s.data.Documents {
					if s.data.Documents[i].ID == documentID {
						s.data.Documents[i].RemoteSource = remoteSource
						existing = s.data.Documents[i]
						break
					}
				}
				flushErr := s.flushLocked()
				s.mu.Unlock()
				if flushErr != nil {
					return Document{}, flushErr
				}
			}
			return existing, nil
		}
	}
	s.mu.RUnlock()

	sourcePath := filepath.Join(s.cfg.StorageDir, "originals", documentID+".pdf")
	if err := os.WriteFile(sourcePath, data, 0600); err != nil {
		return Document{}, fmt.Errorf("save PDF: %w", err)
	}
	outputDir := filepath.Join(s.cfg.StorageDir, "parsed", documentID)
	if err := os.MkdirAll(outputDir, 0700); err != nil {
		return Document{}, fmt.Errorf("create parse output: %w", err)
	}
	markdown, err := s.parseWithMinerU(ctx, sourcePath, outputDir)
	if err != nil {
		return Document{}, err
	}
	chunks := ChunkMarkdown(markdown, s.cfg.ChunkChars, s.cfg.Overlap)
	if len(chunks) == 0 {
		return Document{}, fmt.Errorf("MinerU produced no indexable text")
	}

	indexed := make([]Chunk, 0, len(chunks))
	if s.embedder != nil {
		for i, part := range chunks {
			vec, embedErr := s.embedder.Embed(part.Text)
			if embedErr != nil {
				return Document{}, fmt.Errorf("embed chunk %d: %w", i+1, embedErr)
			}
			indexed = append(indexed, Chunk{
				ID: fmt.Sprintf("chunk-%d", i+1), DocumentID: documentID,
				FileName: fileName, Section: part.Section, Ordinal: i + 1,
				Text: part.Text, Embedding: vec,
			})
		}
	}
	remoteSource := ""
	if s.lightRAG != nil {
		remoteSource, err = s.indexWithLightRAG(ctx, documentID, fileName, markdown)
		remoteErr := err
		if remoteErr != nil {
			if !s.cfg.FallbackLocal {
				return Document{}, fmt.Errorf("index with LightRAG: %w", remoteErr)
			}
			remoteSource = ""
		}
	}
	doc := Document{
		ID: documentID, FileName: fileName, SourcePath: sourcePath,
		ParsedAt: time.Now().Unix(), ChunkCount: len(chunks), RemoteSource: remoteSource,
	}
	s.mu.Lock()
	s.data.Documents = append(s.data.Documents, doc)
	s.data.Chunks = append(s.data.Chunks, indexed...)
	err = s.flushLocked()
	s.mu.Unlock()
	if err != nil {
		return Document{}, err
	}
	return doc, nil
}

func (s *Service) indexWithLightRAG(ctx context.Context, documentID, fileName, markdown string) (string, error) {
	remoteSource := documentID + "-" + strings.TrimSuffix(fileName, filepath.Ext(fileName)) + ".md"
	ingestTimeout := s.cfg.LightRAGIngestTimeout
	if ingestTimeout <= 0 {
		ingestTimeout = 15 * time.Minute
	}
	remoteCtx, cancel := context.WithTimeout(ctx, ingestTimeout)
	defer cancel()
	trackID, err := s.lightRAG.insertText(remoteCtx, markdown, remoteSource)
	if errors.Is(err, errLightRAGDuplicate) {
		return remoteSource, nil
	}
	if err != nil {
		return "", fmt.Errorf("index with LightRAG: %w", err)
	}
	if err := s.lightRAG.waitForTrack(remoteCtx, trackID); err != nil {
		return "", fmt.Errorf("index with LightRAG: %w", err)
	}
	return remoteSource, nil
}

func (s *Service) Search(query string, topK int) ([]SearchResult, error) {
	return s.SearchContext(context.Background(), query, topK)
}

func (s *Service) SearchContext(ctx context.Context, query string, topK int) ([]SearchResult, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return nil, nil
	}
	if topK <= 0 {
		topK = 5
	}
	if s.lightRAG != nil {
		results, remoteErr := s.lightRAG.query(ctx, query, topK)
		if remoteErr == nil && len(results) > 0 {
			return results, nil
		}
		if remoteErr != nil && !s.cfg.FallbackLocal {
			return nil, remoteErr
		}
	}
	if s.embedder == nil {
		return nil, fmt.Errorf("local document fallback has no embedder")
	}
	queryVec, err := s.embedder.Embed(query)
	if err != nil {
		return nil, fmt.Errorf("embed query: %w", err)
	}
	s.mu.RLock()
	results := make([]SearchResult, 0, len(s.data.Chunks))
	for _, chunk := range s.data.Chunks {
		if len(chunk.Embedding) == 0 {
			continue
		}
		results = append(results, SearchResult{
			ChunkID: chunk.ID, FileName: chunk.FileName, Section: chunk.Section,
			Text: chunk.Text, Score: memory.CosineSim(queryVec, chunk.Embedding),
		})
	}
	s.mu.RUnlock()
	sort.Slice(results, func(i, j int) bool { return results[i].Score > results[j].Score })
	if len(results) > topK {
		results = results[:topK]
	}
	return results, nil
}

func (s *Service) parseWithMinerU(parent context.Context, sourcePath, outputDir string) (string, error) {
	command := strings.TrimSpace(s.cfg.MinerUCommand)
	if command == "" {
		return "", fmt.Errorf("MinerU command is not configured")
	}
	if !filepath.IsAbs(command) {
		absolute, err := filepath.Abs(command)
		if err != nil {
			return "", fmt.Errorf("resolve MinerU command: %w", err)
		}
		command = absolute
	}
	if _, err := os.Stat(command); err != nil {
		return "", fmt.Errorf("MinerU is unavailable at %s", command)
	}
	ctx, cancel := context.WithTimeout(parent, s.cfg.Timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, command, "-p", sourcePath, "-o", outputDir, "-b", s.cfg.Backend)
	cmd.Env = append(os.Environ(), "MINERU_MODEL_SOURCE="+s.cfg.ModelSource)
	output, err := cmd.CombinedOutput()
	if ctx.Err() == context.DeadlineExceeded {
		return "", fmt.Errorf("MinerU timed out after %s", s.cfg.Timeout)
	}
	if err != nil {
		return "", fmt.Errorf("MinerU parse failed: %w (%s)", err, tail(string(output), 1200))
	}
	markdownPath, err := largestMarkdown(outputDir)
	if err != nil {
		return "", err
	}
	raw, err := os.ReadFile(markdownPath)
	if err != nil {
		return "", fmt.Errorf("read MinerU markdown: %w", err)
	}
	return string(raw), nil
}

func (s *Service) flushLocked() error {
	raw, err := json.MarshalIndent(s.data, "", "  ")
	if err != nil {
		return fmt.Errorf("encode document index: %w", err)
	}
	tempPath := s.indexPath + ".tmp"
	if err := os.WriteFile(tempPath, raw, 0600); err != nil {
		return fmt.Errorf("write document index: %w", err)
	}
	if err := os.Rename(tempPath, s.indexPath); err != nil {
		return fmt.Errorf("replace document index: %w", err)
	}
	return nil
}

type TextChunk struct {
	Section string
	Text    string
}

func ChunkMarkdown(markdown string, maxChars, overlap int) []TextChunk {
	if maxChars <= 0 {
		maxChars = 1200
	}
	if overlap < 0 || overlap >= maxChars {
		overlap = 0
	}
	lines := strings.Split(strings.ReplaceAll(markdown, "\r\n", "\n"), "\n")
	section := "正文"
	var blocks []TextChunk
	var paragraph strings.Builder
	flushParagraph := func() {
		text := strings.TrimSpace(paragraph.String())
		paragraph.Reset()
		if text != "" {
			blocks = append(blocks, TextChunk{Section: section, Text: text})
		}
	}
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "#") {
			flushParagraph()
			heading := strings.TrimSpace(strings.TrimLeft(trimmed, "#"))
			if heading != "" {
				section = heading
			}
			continue
		}
		if trimmed == "" {
			flushParagraph()
			continue
		}
		if paragraph.Len() > 0 {
			paragraph.WriteByte('\n')
		}
		paragraph.WriteString(trimmed)
	}
	flushParagraph()

	var out []TextChunk
	for _, block := range blocks {
		runes := []rune(block.Text)
		for start := 0; start < len(runes); {
			end := start + maxChars
			if end > len(runes) {
				end = len(runes)
			}
			text := strings.TrimSpace(string(runes[start:end]))
			if utf8.RuneCountInString(text) > 0 {
				out = append(out, TextChunk{Section: block.Section, Text: text})
			}
			if end == len(runes) {
				break
			}
			start = end - overlap
		}
	}
	return out
}

var unsafeName = regexp.MustCompile(`[^a-zA-Z0-9._\-\p{Han}]+`)

func safePDFName(name string) string {
	name = filepath.Base(strings.TrimSpace(name))
	name = unsafeName.ReplaceAllString(name, "_")
	if name == "" || name == "." || name == ".pdf" {
		return "document.pdf"
	}
	if !strings.EqualFold(filepath.Ext(name), ".pdf") {
		name += ".pdf"
	}
	return name
}

func largestMarkdown(root string) (string, error) {
	var chosen string
	var chosenSize int64
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() || !strings.EqualFold(filepath.Ext(path), ".md") {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if info.Size() > chosenSize {
			chosen, chosenSize = path, info.Size()
		}
		return nil
	})
	if err != nil {
		return "", fmt.Errorf("scan MinerU output: %w", err)
	}
	if chosen == "" {
		return "", fmt.Errorf("MinerU output contains no markdown")
	}
	return chosen, nil
}

func tail(text string, max int) string {
	runes := []rune(strings.TrimSpace(text))
	if len(runes) <= max {
		return string(runes)
	}
	return string(runes[len(runes)-max:])
}
