# OwnTrack Lite

OwnTracks(HTTP 모드) 위치·Wi-Fi·배터리 기록을 저장하고 탐색·공유·디지털 증빙하기 위한 **초경량 단일 Docker 컨테이너(Go + SQLite WAL + 내장 React/Leaflet)** 트래커입니다.

---

## 스크린샷

<p align="center">
  <img src="./docs/images/map-timeline.png" alt="지도 · 타임라인 · 실시간 LIVE 카드" width="100%" /><br/>
  <sub><b>지도 · 타임라인 · 실시간 LIVE 카드</b></sub>
</p>

<table width="100%">
  <tr>
    <th width="50%" align="center">연도별 · 월별 이동 통계</th>
    <th width="50%" align="center">공개 위치 공유 (<code>/sharing/:slug</code>)</th>
  </tr>
  <tr>
    <td width="50%" align="center" valign="top">
      <img src="./docs/images/insights.png" alt="연도별 · 월별 이동 통계" width="100%" />
    </td>
    <td width="50%" align="center" valign="top">
      <img src="./docs/images/sharing.png" alt="공개 위치 공유" width="100%" />
    </td>
  </tr>
</table>

---

## 주요 특징

- **단일 컨테이너 · 저메모리**: 빌드된 React/Leaflet UI가 Go 바이너리에 내장되어 별도 DB 서버 없이 SQLite(WAL) 파일 하나로 동작합니다. 평상시 메모리 사용량은 20~60MB 수준이며 `linux/amd64` · `linux/arm64` 멀티 아키텍처를 지원합니다.
- **실시간 지도 · 타임라인 · 경로 재생**: 8종 지도 타일(OSM, Google 한글/위성/지형/미니멀/다크, Esri 위성, Topo), 라이트/다크 테마, 모바일 접기/펼치기 UI, 15초 자동 갱신 LIVE 카드(배터리·충전 상태·고도·Wi-Fi·외부 IP 포함), 배속·추적·슬라이더 경로 재생을 지원합니다.
- **장소 규칙(Place Anchor) · 자동 체류 · GPS 보정**: `반경 + Wi-Fi`, `BSSID 전용`, `반경 전용` 매칭과 드래그 기반 반경 편집을 제공하며, 미등록 장소 자동 체류 감지(AutoStay) 및 실내 바운스·V-스파이크 보정(원본 100% 보존)을 지원합니다.
- **Wi-Fi 이력 · 포인트 표 · 역지오코딩**: SSID/BSSID별 최초·최근 연결 및 30분 단위 세션 이력, 검색/필터/정렬 가능한 표 목록, 공인 외부 IP 자동 기록, OSM Nominatim(`accept-language=ko`) 한글 주소 자동 캐싱(선택적 로컬 Photon 연동 지원)을 제공합니다.
- **통계 & 디지털 증빙 (RFC 3161 TSA)**: 연도별/월별 이동 거리·방문 국가·도시 통계(`/insights`), 매일 `AUTO_TSA_TIME`(기본 `00:05`)에 전일 정규화 해시(32바이트)만 외부 무료 공인 TSA로 봉인하는 해시 체인, 무설치 지도 뷰어(`MAP_VIEWER.html`)가 포함된 원클릭 증빙 패키지(`.zip`, `/report`)를 제공합니다.
- **안전한 위치 공유 (`/sharing/:slug`)**: `실시간`, `과거 기간`, `실시간 + 과거` 3가지 모드와 선택적 비밀번호 보호(`Argon2id` 해싱), 만료 시각, 고급 레이어 허용 옵션을 제공하며, 공유 응답에서 Wi-Fi SSID/BSSID 및 외부 IP를 자동 제거합니다.

---

## 빠른 시작 (Docker Compose)

```bash
git clone https://github.com/ttukttakttukttak/owntrack-lite.git
cd owntrack-lite

cp docker-compose.example.yaml docker-compose.yaml
cp .env.example .env

# 강력한 랜덤 토큰/시크릿 생성 (API_TOKEN, AUTH_PASS, SESSION_SECRET에 각각 입력)
openssl rand -hex 24
chmod 600 .env

docker compose up -d
docker compose logs -f --tail 50
curl -s http://127.0.0.1:8080/api/health
```

> 소스에서 직접 빌드하려면 `docker-compose.yaml`의 `build:` 주석을 해제하고 `docker compose up -d --build`를 실행하세요.

### 업데이트

```bash
docker compose pull && docker compose up -d && docker image prune -f
```

---

## 주요 환경변수

| 변수명 | 기본값 | 설명 |
| :--- | :--- | :--- |
| `OWNTRACK_PORT` | `8080` | 호스트 공개 포트 |
| `TZ` | `Asia/Seoul` | 로그·일일 봉인·기본 시간대 |
| `API_TOKEN` | (빈 값) | OwnTracks 수신 인증 토큰 (**외부 공개 시 필수**) |
| `AUTH_USER` / `AUTH_PASS` | (빈 값) | 웹 UI 자체 로그인 계정 (`AUTH_PASS`는 `Argon2id` 해시(권장), `PBKDF2` 해시, 평문 지원) |
| `SESSION_SECRET` | (빈 값) | 세션·공유 쿠키 HMAC 서명 키 |
| `TRUST_PROXY_AUTH` | `false` | Authentik 등 신뢰 가능한 Forward Auth 프록시 뒤에서만 `true` |
| `AUTO_TSA_TIME` | `00:05` | 일일 자동 RFC 3161 TSA 봉인 시각 (`HH:MM`, `TZ` 기준) |
| `DISABLE_AUTO_TSA` | `false` | `true` 설정 시 자동 일일 TSA 봉인 비활성화 |
| `LOG_INGEST` | `error` | 수신 로그 레벨: `error`(오류만) / `info`(간략 1줄) / `debug`(전체) |
| `PHOTON_URL` | (빈 값) | 선택(불필요): 로컬 Photon 역지오코딩 서버 URL. 미설정 시 기본 OSM Nominatim으로 자동 동작 |

전체 환경변수, 볼륨 권한(`PUID`/`PGID`), Authentik 예외 경로 설정, Photon 연동, 백업·복구는 [docs/deployment.md](./docs/deployment.md)를 참고하세요.

---

## OwnTracks 앱 연결 (HTTP 모드)

- **URL**: `https://<도메인>/api/v1/owntracks/points?api_key=<API_TOKEN>`
- Wi-Fi SSID/BSSID 수집을 위해 스마트폰에서 **위치 권한 항상 허용 + 정확한 위치 사용**을 켜세요.

---

## 문서 및 보안

- [문서 안내 (docs/README.md)](./docs/README.md)
- [아키텍처 · DB 스키마 · API 명세 (docs/architecture.md)](./docs/architecture.md)
- [Docker 배포 · 운영 가이드 (docs/deployment.md)](./docs/deployment.md)
- [보안 설계 · 디지털 증빙 검증 (docs/security-and-evidence.md)](./docs/security-and-evidence.md)
- [보안 정책 및 취약점 제보 (SECURITY.md)](./SECURITY.md)

---

## 라이선스

[MIT License](./LICENSE)
