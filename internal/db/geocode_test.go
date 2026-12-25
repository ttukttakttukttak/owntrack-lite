package db

import "testing"

func TestHasHangulAndFormatNominatimKorean(t *testing.T) {
	if !HasHangul("서울특별시 중구 태평로1가 세종대로") {
		t.Fatalf("expected Hangul to be detected")
	}
	if HasHangul("Gyeonggi-do Seongnam-si Bundang-gu") {
		t.Fatalf("expected English romaji to report false for HasHangul")
	}
	if !IsCleanKoreanAddress("서울특별시 중구 세종대로 110") {
		t.Fatalf("expected clean Korean address to return true")
	}
	if IsCleanKoreanAddress("Gyeonggi-do Seongnam-si Bundang-gu 판교역로 166") {
		t.Fatalf("expected mixed English+Korean address to require Korean upgrade")
	}

	kr := formatNominatimKorean("세종대로, 태평로1가, 중구, 서울특별시, 04524, 대한민국", "kr")
	if kr != "서울특별시 중구 태평로1가 세종대로" {
		t.Fatalf("unexpected KR format: %q", kr)
	}

	jp := formatNominatimKorean("東京駅, 丸の内一丁目, 丸の内, 치요다구, 도쿄도, 100-0005, 일본", "jp")
	wantJP := "일본 도쿄도 치요다구 丸の内 丸の内一丁目 東京駅"
	if jp != wantJP {
		t.Fatalf("unexpected JP format: got %q want %q", jp, wantJP)
	}
}
