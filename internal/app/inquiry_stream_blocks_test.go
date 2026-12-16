package app

import (
	"testing"
)

func TestBuildInquiryStreamBlocksInterleavesToolsAndText(t *testing.T) {
	t.Parallel()
	timeline := []string{
		"[thinking] 코드를 먼저 확인해야 함",
		"먼저 관련 파일을 읽어 보겠습니다.",
		`[tool] read {"filePath":"a.go"} => package a`,
		`[tool] read {"filePath":"a.go"} => package a`, // consecutive duplicate deduplicated
		"원인을 찾았습니다. 테스트를 실행합니다.",
		`[tool] bash {"command":"go test ./..."} => PASS`,
		"모든 테스트가 통과했습니다.",
	}
	blocks := buildInquiryStreamBlocks(timeline, "모든 테스트가 통과했습니다.")
	if len(blocks) != 6 {
		t.Fatalf("expected 6 interleaved blocks (thinking, text, tool, text, tool, text), got %d: %+v", len(blocks), blocks)
	}
	wantKinds := []string{"thinking", "text", "tool", "text", "tool", "text"}
	for i, want := range wantKinds {
		if blocks[i].Kind != want {
			t.Fatalf("block[%d]: want kind=%q, got %q (%+v)", i, want, blocks[i].Kind, blocks[i])
		}
	}
	if len(blocks[2].Lines) != 1 {
		t.Fatalf("expected consecutive duplicate tool line deduplicated, got %+v", blocks[2].Lines)
	}
	if blocks[1].Text != "먼저 관련 파일을 읽어 보겠습니다." || blocks[3].Text != "원인을 찾았습니다. 테스트를 실행합니다." || blocks[5].Text != "모든 테스트가 통과했습니다." {
		t.Fatalf("unexpected interleaved text blocks: %+v", blocks)
	}

	// Text-only timeline returns nil (keeps simple replies compact).
	if simple := buildInquiryStreamBlocks([]string{"단순 답변입니다."}, "단순 답변입니다."); simple != nil {
		t.Fatalf("expected nil stream_blocks for text-only inquiry, got %+v", simple)
	}
}
