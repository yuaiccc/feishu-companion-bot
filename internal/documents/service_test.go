package documents

import (
	"strings"
	"testing"

	"feishu-companion-bot/internal/memory"
)

func TestChunkMarkdownPreservesSectionsAndOverlap(t *testing.T) {
	input := "# 第一章\n\n" + strings.Repeat("甲", 14) + "\n\n## 第二章\n\n" + strings.Repeat("乙", 8)
	chunks := ChunkMarkdown(input, 10, 2)
	if len(chunks) != 3 {
		t.Fatalf("chunks=%d, want 3", len(chunks))
	}
	if chunks[0].Section != "第一章" || chunks[2].Section != "第二章" {
		t.Fatalf("sections not preserved: %#v", chunks)
	}
	if !strings.HasPrefix(chunks[1].Text, "甲甲") {
		t.Fatalf("expected overlap in second chunk: %q", chunks[1].Text)
	}
}

func TestIndexSearchAndPersistence(t *testing.T) {
	dir := t.TempDir()
	service, err := NewService(Config{StorageDir: dir}, &memory.HashEmbedder{})
	if err != nil {
		t.Fatal(err)
	}
	service.data = indexData{
		Documents: []Document{{ID: "doc", FileName: "paper.pdf", ChunkCount: 1}},
		Chunks: []Chunk{{
			ID: "chunk-1", DocumentID: "doc", FileName: "paper.pdf",
			Section: "结论", Text: "向量检索需要可复现评测",
		}},
	}
	vec, err := service.embedder.Embed(service.data.Chunks[0].Text)
	if err != nil {
		t.Fatal(err)
	}
	service.data.Chunks[0].Embedding = vec
	service.mu.Lock()
	err = service.flushLocked()
	service.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	reloaded, err := NewService(Config{StorageDir: dir}, &memory.HashEmbedder{})
	if err != nil {
		t.Fatal(err)
	}
	results, err := reloaded.Search("向量检索需要可复现评测", 3)
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 || results[0].Citation() != "[paper.pdf#chunk-1]" {
		t.Fatalf("unexpected results: %#v", results)
	}
}
