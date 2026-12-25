# OwnTrack Lite 아키텍처 및 API 명세

OwnTrack Lite는 **단일 Go 바이너리(빌드된 React 프론트엔드 내장) + 단일 SQLite(WAL) 데이터베이스**로 동작하는 초경량 위치·Wi-Fi 트래커, 위치 공유 서버 및 디지털 증빙 시스템입니다.

---

## 1. 전체 시스템 아키텍처

```mermaid
---
config:
  flowchart:
    padding: 20
    wrappingWidth: 320
  themeVariables:
    fontFamily: "'Malgun Gothic', 'Apple SD Gothic Neo', 'Noto Sans KR', sans-serif"
    fontSize: "13px"
---
flowchart LR
  Phone["스마트폰 OwnTracks 앱<br/>(HTTP POST · GPS/Wi-Fi/배터리)"] -->|HTTPS| Proxy["리버스 프록시<br/>(Nginx / NPM / Caddy / CF)<br/>+ 선택: Authentik Forward Auth"]
  Browser["소유자 브라우저<br/>(PC / 모바일)"] -->|HTTPS| Proxy
  Guest["공유 링크 열람자<br/>(/sharing/:slug)"] -->|HTTPS| Proxy

  subgraph Container["OwnTrack Lite 단일 컨테이너<br/>(Go + Embedded React/Leaflet)"]
    Router["internal/api<br/>인증 · CSRF · 보안헤더 · 라우팅"]
    Ingest["internal/owntracks<br/>페이로드 파싱 · 외부 IP · 수신시각"]
    Engine["internal/engine<br/>장소 매칭 · 스파이크 보정 · AutoStay"]
    Proof["internal/proof<br/>RFC 3161 TSA · 해시 체인<br/>자동 봉인/백필"]
    Shares["internal/api/shares.go<br/>공유 링크 · 민감정보 제거"]
    Store["internal/db<br/>SQLite WAL 저장소 · 통계<br/>지오코딩 캐시"]
    SPA["web/dist (web_embed.go)<br/>React 19 + Leaflet + Lucide"]
  end

  Proxy --> Router
  Router --> Ingest --> Store
  Router --> Engine --> Store
  Router --> Proof --> Store
  Router --> Shares --> Store
  Router --> SPA

  Store <-->|"11m 격자 캐시<br/>(250ms 예산)"| Photon["로컬 Photon 서버<br/>(선택)"]
  Store <-->|"한글 주소 업그레이드<br/>(1.15s 제한)"| Nominatim["Nominatim API<br/>(accept-language=ko)"]
  Proof -->|"32바이트 SHA-256 해시만 전송"| TSA["외부 무료 공인 TSA<br/>(DigiCert → Sectigo → FreeTSA)"]
```

---

## 2. 디렉터리 및 모듈 구조

### 루트 (`/`)
| 파일 / 폴더 | 역할 |
| :--- | :--- |
| `go.mod`, `go.sum` | Go 모듈 정의 및 순수 Go SQLite 드라이버(`modernc.org/sqlite`) 의존성·체크섬 |
| `web_embed.go` | `//go:embed all:web/dist`로 빌드된 React 정적 에셋을 Go 바이너리에 내장 |
| `Dockerfile` | 멀티 아키텍처(`linux/amd64`, `linux/arm64`) 크로스 컴파일 멀티 스테이지 빌드 (Node 24 웹 빌드 → Go CGO_ENABLED=0 정적 빌드 → Alpine 런타임 + `su-exec` non-root) |
| `docker-compose.example.yaml` | 보안 하드닝이 적용된 Docker Compose 템플릿 (`read_only`, `cap_drop: ALL`, `no-new-privileges`, `tmpfs`, 로그 로테이션, `/data` 볼륨). 로컬 복사본 `docker-compose.yaml`은 `.gitignore` 처리 |
| `docker-entrypoint.sh` | 컨테이너 기동 시 `/data` 소유 UID/GID 자동 감지 및 Btrfs/SMB ACL 대응 쓰기 테스트 후 non-root 권한으로 서버 실행 |
| `.env.example` | 환경변수 템플릿 (실제 `.env`는 `.gitignore`로 커밋 제외) |
| `.github/workflows/ci.yml` | PR 및 비-`main` 푸시 시 `go vet`, `go test`, `web` 빌드 검증 |
| `.github/workflows/docker-ghcr.yml` | `main`/태그 푸시 시 `go vet`·`go test` 실행 후 `linux/amd64,linux/arm64` 멀티 아키텍처 GHCR 이미지 빌드·푸시 및 구버전 자동 정리(최신 3개 + `latest`/`v*` 유지) |
| `docs/` | 아키텍처, 배포, 보안·증빙 상세 문서 |

### 백엔드 (`cmd/`, `internal/`)

| 패키지 / 파일 | 역할 |
| :--- | :--- |
| `cmd/owntrack-lite/main.go` | 진입점. 설정 로드, SQLite 오픈·자동 마이그레이션, HTTP 서버(Slowloris 방어 타임아웃 포함), `healthcheck` 서브커맨드, 일일 자동 봉인 스케줄러(`proof.StartAutoSealer`) 기동, Graceful Shutdown |
| `internal/config/config.go` | 환경변수 로드 (`LISTEN_ADDR`, `DB_PATH`, `API_TOKEN`, `AUTH_USER`, `AUTH_PASS`, `SESSION_SECRET`, `TRUST_PROXY_AUTH`, `PHOTON_URL`, `NOMINATIM_URL`, `TZ`, `DEFAULT_MAX_ACC`, `CORS_ORIGIN`, `TSA_URL`, `AUTO_TSA_TIME`, `DISABLE_AUTO_TSA`, `LOG_INGEST`) 및 `NormalizeLogIngest` 헬퍼 |
| `internal/api/router.go` | 라우팅, 보안 헤더(CSP, `X-Frame-Options`, `nosniff`, `Referrer-Policy`, `Permissions-Policy`), 요청 로깅(`LOG_INGEST` 연동 수신 로그 필터링 및 쿼리 토큰 마스킹), 수신 인증(`wrapIngestAuth`), 웹 UI 인증 및 CSRF 검증(`wrapUIAuth`), 타임라인·장소·Wi-Fi·통계·지오코딩·SPA 핸들러 |
| `internal/api/auth.go` | HMAC-SHA256 세션 쿠키(`HttpOnly`, `SameSite=Lax`, HTTPS `Secure`, 7일), 로그인/로그아웃/상태 확인(`/api/auth/*`), IP별 브루트포스 제한(5분당 10회 + 메모리 자동 정리), 쿠키 변경 요청 동일 출처(`Origin`/`Sec-Fetch-Site`) CSRF 검증 |
| `internal/api/evidence.go` | 결정적 원본 CSV/JSON 빌더(다운로드 해시 100% 일치), 증빙 요약(`/api/evidence/summary`), 원클릭 증빙 패키지 `.zip`(`/api/evidence/bundle`), 일일 수동 봉인(`/api/proofs/seal`), 백필 제어(`/api/proofs/backfill`, `/stop`), 검증 안내서(`VERIFY.txt`, `VERIFY_GUIDE.html`) |
| `internal/api/evidence_map.go` | 증빙 `.zip`에 포함되는 무설치 단독 실행 지도 뷰어(`MAP_VIEWER.html`, Canvas 기반 Web Mercator + 온라인 타일/오프라인 격자 지원) 생성기 |
| `internal/api/shares.go` | 소유자 실시간 위치(`/api/live`), 공유 링크 관리 CRUD(`/api/shares`, `/api/shares/{id}`), 공개 공유 열람 API(`/api/sharing/{slug}/*`), 비밀번호 쿠키 서명·검증, 공유 응답 민감정보 자동 제거 |
| `internal/owntracks/handler.go` | OwnTracks HTTP JSON 단건/배열 파싱, `devices`·`wifi_networks` 자동 Upsert, 프록시 검증 기반 **공인 외부 IP(`ExtractExternalIP`)** 추출(사설/루프백/CGNAT 제외), 서버 수신 시각(`received_at`) 기록, 배터리/충전 상태(`batt`, `bs`) 저장, `LOG_INGEST` 레벨별 수신 로깅 |
| `internal/db/db.go` | SQLite WAL 연결 관리, 9개 테이블 스키마 생성, 무손실 자동 컬럼 마이그레이션(`ensureColumn`), `meta` 키-값 헬퍼 |
| `internal/db/points.go` | 기기·Wi-Fi·포인트 CRUD, 중복 수신 방지, 기기 표시명 추출(`DeviceDisplayName`), 기간/기기/Wi-Fi 필터 조회, 최신 포인트 조회, 30분 단위 Wi-Fi 연결 세션 이력(`GetWifiHistory`), 활성 일자 집계, DB 통계 |
| `internal/db/places.go` | 장소 규칙(Place Anchor) 입력 검증(`sanitizePlace`: 좌표·반경·매칭 모드·hex 색상) 및 CRUD |
| `internal/db/geocode.go` | ~11m 격자(`%.4f,%.4f`) 배치 주소 조회, 로컬 Photon 우선 조회, `nominatim.openstreetmap.org` 1.15초 속도 제한 한글 역지오코딩(`accept-language=ko`), 한글 주소 판별·정규화 |
| `internal/db/geocode_backfill.go` | 기존 캐시의 영문/혼합 주소를 최신순으로 한글 주소로 재변환하는 재개 가능 백그라운드 `GeocodeBackfillManager` |
| `internal/db/stats.go` | 전체 포인트 단일 순차 스캔으로 월별 이동 거리(정확도·정지·순간이동 필터 적용), 활동 일수, 방문 국가·도시를 집계해 `monthly_stats`에 캐싱하고 연도별/전체 롤업 반환 |
| `internal/db/proofs.go` | 일일 RFC 3161 TSA 봉인 기록(`daily_proofs`) 조회·저장, 직전 봉인 해시 조회(`GetPrevManifestHash`), 미봉인 과거 날짜 조회(`ListUnsealedPastDays`) |
| `internal/db/pwhash.go` | 공용 비밀번호 해싱/검증 (`Argon2id` 기본 `m=19456,t=2,p=1` + 동시 2건 세마포어 OOM 방어, `PBKDF2` 하위 호환, `:` 구분자 및 fail-closed 검증) |
| `internal/db/shares.go` | 공유 링크 CRUD, 슬러그 생성/검증, `Argon2id` 비밀번호 해싱(기존 `pbkdf2_sha256` 검증 호환), 쿠키 무효화용 `SharePasswordVersion`, 조회수/최근 열람 시각 업데이트 |
| `internal/engine/timeline.go` | 장소 매칭(`MatchPlace`), 정확도 필터링, GPS 스파이크 보정(Pass 1.5), 등록 장소 체류 합치기, 미등록 장소 자동 체류 감지(`AutoStay`), 이동 거리 계산, 기간 내 Wi-Fi 요약 |
| `internal/proof/tsa.go` | 순수 Go RFC 3161 ASN.1 DER 클라이언트(`BuildTSQ`, `ValidateTSR`, `RequestTimestampDigest`), DigiCert → Sectigo → FreeTSA 폴백 |
| `internal/proof/sealer.go` | 정규화 포인트 JSON(`CanonicalPointsJSON`), 해시 체인 `DailyManifest`, 일일 봉인(`SealDay`), 실시간 DB 변조 대조(`VerifyDayProof`), 절대 시각 기반 일일 자동 봉인 스케줄러(`StartAutoSealer`, `AUTO_TSA_TIME`) |
| `internal/proof/backfill.go` | 미봉인 과거 날짜를 오래된 날부터 2.5초 간격으로 안전하게 봉인하는 `BackfillManager`(연속 5회 실패 시 자동 중단, 재시작 시 이어서 진행) |

### 프론트엔드 (`web/src/`)

| 파일 | 역할 |
| :--- | :--- |
| `main.tsx` | 경로 분기 진입점 (`/report` → `ReportPage`, `/sharing/:slug` → `SharingPage`, 그 외 → `App`) |
| `types.ts`, `api.ts` | 백엔드 API 1:1 TypeScript 타입 정의 및 `fetch` 클라이언트/Export URL 빌더 |
| `utils.ts`, `report.ts` | 시간대 변환, 날짜/시간/거리/배터리 충전 상태 포맷터, `/report` 탭 전환 캐시 유틸 |
| `index.css` | 라이트(기본)/다크 CSS 변수 테마, 반응형 레이아웃, 선택 포인트 표적, 드래그 핸들, 인쇄 스타일 |
| `App.tsx` | 메인 SPA 컨테이너 (상단 단일 행 네비게이션, 기간/필터, 실시간 LIVE 카드, 경로 재생 바, 타임라인/장소/Wi-Fi 사이드바, 모달 상태 관리) |
| `components/MapView.tsx` | Leaflet 지도 렌더러 (8종 타일: OSM, Google 한글/위성/지형/미니멀/다크, Esri 위성, Topo), 경로·원본 오버레이, 동일 장소 총 체류 시간 합산 핀, LIVE 마커, 선택 표적 마커, 장소 드래그 편집 레이어 |
| `components/PlaceModal.tsx` | 플로팅 장소 규칙 편집기 (지도 중심 핀·반경 핸들 드래그와 양방향 동기화) |
| `components/PointsTableView.tsx` | 검색·구분 필터·정렬·페이지네이션 지원 표 목록 (체류 구역 펼치기 / 전체 원본 포인트 보기, 지도 분할/전체화면 전환) |
| `components/InsightsView.tsx` | 연도별·월별 통계 페이지 (12개월 그리드/막대 차트, 이동 거리, 활동 일수, 방문 국가·도시 분석) |
| `components/ReportPage.tsx` | `/report` 디지털 증빙 리포트 (PDF 인쇄, CSV/JSON SHA-256 표시, 일일 TSA 검증 표, 수동 봉인 및 과거 전체 백필 제어, 증빙 `.zip` 다운로드) |
| `components/ShareManagerModal.tsx` | 공유 링크 생성/수정/삭제 모달 (모드, 슬러그, 비밀번호, 만료 시간, 장소명 표시, 고급 레이어 허용 설정) |
| `components/SharingPage.tsx` | `/sharing/:slug` 외부 열람 전용 페이지 (실시간 자동 갱신, 과거 타임라인 탐색, 비밀번호 잠금 화면, `allow_advanced_layers` 연동 고급 레이어) |
| `components/LoginView.tsx` | 자체 로그인 화면 (`AUTH_USER`/`AUTH_PASS` 설정 시 표시) |

---

## 3. SQLite 데이터베이스 스키마 및 튜닝

연결 DSN (`internal/db/db.go`):
- `busy_timeout=10000`, `journal_mode=WAL`, `synchronous=NORMAL`, `foreign_keys=ON`, `cache_size=-65536` (약 64MB), `temp_store=MEMORY`
- `SetMaxOpenConns(4)`, `SetMaxIdleConns(4)` (WAL 동시 읽기 성능 확보 + 단일 쓰기 충돌 완화)
- 서버 기동 시 `migrateSchema()`가 `CREATE TABLE IF NOT EXISTS`와 `ensureColumn()`으로 기존 DB를 무손실 자동 마이그레이션합니다.

| 테이블 | 주요 컬럼 | 인덱스 / 제약 |
| :--- | :--- | :--- |
| `points` | `id`, `device_id`, `tst`, `lat`, `lon`, `acc`, `alt`, `vel`, `cog`, `batt`, `bs`, `conn`, `trig`, `wifi_id`, `client_ip`, `received_at`, `source`, `source_id` | `idx_points_tst_dev(tst, device_id)`, `idx_points_wifi(wifi_id) WHERE wifi_id IS NOT NULL` |
| `devices` | `id`, `tid`, `topic`, `name`, `last_seen` | `UNIQUE(tid, topic)` |
| `wifi_networks` | `id`, `ssid`, `bssid`, `first_seen`, `last_seen`, `point_count` | `UNIQUE(ssid, bssid)` |
| `places` | `id`, `name`, `lat`, `lon`, `radius_m`, `ssid`, `bssid`, `match_mode`, `color`, `priority`, `created_at` | `priority DESC, radius_m ASC` 조회 정렬 |
| `geocode_cache` | `grid_key`, `label`, `city`, `country`, `lang`, `updated_at` | `grid_key PRIMARY KEY` (`%.4f,%.4f`, 약 11m 격자) |
| `monthly_stats` | `ym`, `year`, `month`, `point_count`, `active_days`, `distance_m`, `countries_json`, `cities_json`, `updated_at` | `ym PRIMARY KEY` (`YYYY-MM`) |
| `daily_proofs` | `day`, `tz`, `from_tst`, `to_tst`, `point_count`, `points_sha256`, `prev_manifest_sha256`, `manifest_json`, `manifest_sha256`, `tsa_url`, `tsr_blob`, `sealed_at` | `day PRIMARY KEY` (`YYYY-MM-DD`) |
| `shares` | `id`, `slug`, `name`, `mode`, `device_id`, `from_tst`, `to_tst`, `live_trail_hours`, `password_hash`, `show_places`, `allow_advanced_layers`, `expires_at`, `enabled`, `view_count`, `last_viewed_at`, `created_at`, `updated_at` | `slug UNIQUE`, `idx_shares_slug(slug)` |
| `meta` | `key`, `value` | `key PRIMARY KEY` |

---

## 4. 타임라인 및 공간 처리 엔진 (`internal/engine/timeline.go`)

원본 DB 데이터는 절대 수정하지 않으며, 조회 시점에만 다음 파이프라인을 적용해 타임라인을 구성합니다.

```mermaid
---
config:
  flowchart:
    padding: 20
    wrappingWidth: 320
  themeVariables:
    fontFamily: "'Malgun Gothic', 'Apple SD Gothic Neo', 'Noto Sans KR', sans-serif"
    fontSize: "13px"
---
flowchart TD
  Raw["원본 points (tst ASC)"] --> Match["1. 장소 규칙 매칭<br/>(priority DESC, radius_m ASC)<br/>bssid_only / wifi_and_radius / radius_only"]
  Match --> Acc["2. GPS 정확도(acc) 필터<br/>(장소 매칭된 실내 포인트는 보존)"]
  Acc --> Smooth15A["3A. 실내 바운스 브리지 (SmoothSpikes)<br/>동일 장소 이탈 후 600s·10pt 이내 복귀 시<br/>실제 외출이 아니면 체류로 연결"]
  Smooth15A --> Smooth15B["3B. V-스파이크 · 순간이동 제거<br/>1~2pt 급격한 튐(속도>55m/s 또는<br/>왕복 대비 순이동 ≤35%) 뷰 레이어 제외"]
  Smooth15B --> Collapse["4. 등록 장소 연속 체류 합치기<br/>(SSID/BSSID/IP 빈도순 집계,<br/>배터리 최소/최대)"]
  Collapse --> AutoStay["5. 미등록 장소 자동 체류 (AutoStay)<br/>정확도 가중 중심 · 반경 50m · 5분 이상 · 3pt 이상<br/>1pt 글리치 허용 · 2시간 이상 공백 분리"]
  AutoStay --> Out["TimelineResponse<br/>(items, route, total_distance_m,<br/>wifi_summary)"]
```

- **장소 매칭 우선순위**: `priority DESC, radius_m ASC, id ASC` 순으로 검사하며, `wifi_and_radius` 모드에서는 같은 SSID라도 좌표·반경으로 서로 다른 장소를 구분할 수 있습니다.
- **AutoStay 가중치**: 정확도가 좋을수록 중심 좌표 계산에 높은 가중치(`acc <= 10m` → `1.0`, 그 외 `10.0 / acc`)를 부여합니다. 동일 BSSID가 유지되는 경우 반경의 `2.2배`까지 같은 체류로 인정해 실내 드리프트에 강합니다.

---

## 5. 역지오코딩 파이프라인 (`internal/db/geocode*.go`)

1. **약 11m 격자 캐시**: 소수점 4자리(`%.4f,%.4f`)로 양자화해 중복 외부 요청을 방지합니다.
2. **타임라인/LIVE 응답 최적화**:
   - 캐시 조회 시 이미 깔끔한 한글 주소(`IsCleanKoreanAddress`)이거나 `lang='ko'`로 변환된 항목은 즉시 반환합니다.
   - `PHOTON_URL`이 설정된 경우, 미변환 항목(체류 장소 및 최신 항목 우선)에 대해 **최대 250ms 예산**으로 최대 15건까지 로컬 Photon을 조회해 즉시 한글 주소를 채웁니다.
   - 남은 미변환/영문 혼합 좌표는 백그라운드 워커 큐(`geoCh`, 버퍼 256)에 넣어 `Nominatim(accept-language=ko)`로 순차 업그레이드합니다.
3. **공용 Nominatim 예의 제한**: `nominatim.openstreetmap.org` 호출 시 전역 뮤텍스로 최소 **1.15초 간격**을 엄격히 유지하며, 결과를 한국어 큰 단위 → 작은 단위 순서로 정규화(우편번호·국내 `대한민국` 접두 제거)합니다.
4. **백그라운드 일괄 변환(`GeocodeBackfillManager`)**: `/api/geocode/backfill`로 기존 캐시의 영문/혼합 주소를 최신순으로 일괄 재변환하고, 진행 중 중단 및 재개가 가능합니다.

---

## 6. HTTP API 명세

### 헬스체크 및 인증 (비인증)
| 메서드 | 경로 | 설명 |
| :--- | :--- | :--- |
| `GET` | `/api/health` | 컨테이너 헬스체크 (`{"status":"ok"}`) |
| `GET` | `/api/auth/me` | 현재 인증 상태·모드(`session`/`authentik`/`basic`/`token`/`none`) 조회 |
| `POST` | `/api/auth/login` | 자체 로그인 (`HttpOnly` HMAC-SHA256 세션 쿠키 발급, 5분당 10회 실패 제한) |
| `POST` | `/api/auth/logout` | 세션 쿠키 삭제 |

### OwnTracks 수신 (`POST` 전용 · `API_TOKEN` 또는 Basic Auth)
| 메서드 | 경로 | 설명 |
| :--- | :--- | :--- |
| `POST` | `/api/v1/owntracks/points` | OwnTracks HTTP 위치 수신 (권장) |
| `POST` | `/api/owntracks`, `/pub` | 호환 수신 경로 (`?api_key=`, `?token=`, `Authorization: Bearer`, Basic Auth 지원) |

### 소유자 앱 API (`wrapUIAuth` + 쿠키 변경 요청 CSRF 검증)
| 메서드 | 경로 | 설명 |
| :--- | :--- | :--- |
| `GET` | `/api/stats` | 전체 포인트, Wi-Fi, 기기, 장소 수 및 DB 용량 |
| `GET`, `POST` | `/api/stats/travel` | 연도별/월별 이동 거리·활동 일수·방문 국가·도시 (`rebuild=true` 또는 `POST`로 강제 재계산) |
| `GET` | `/api/devices` | 등록된 기기 목록 |
| `GET` | `/api/live` | 최신 위치 1건 (`device_id` 필터, Wi-Fi/외부 IP/주소 포함) |
| `GET` | `/api/days` | 캘린더 표시용 활성 일자별 포인트 수 |
| `GET` | `/api/timeline` | 타임라인 조회 (`from`, `to`, `device_id`, `wifi_id`, `max_acc`, `collapse`, `auto_stay`, `smooth`, `raw`) |
| `GET` | `/api/wifis` | Wi-Fi 목록 및 검색 (`q`, `limit`) |
| `GET` | `/api/wifis/{id}/history` | 특정 Wi-Fi의 최신 위치 및 30분 단위 연결 세션 목록 |
| `GET`, `POST` | `/api/places` | 장소 규칙 목록 조회 / 생성 |
| `PUT`, `DELETE` | `/api/places/{id}` | 장소 규칙 수정 / 삭제 |
| `GET` | `/api/geocode` | 좌표 역지오코딩 단건 조회 (`lat`, `lon`) |
| `GET`, `POST` | `/api/geocode/backfill` | 한글 주소 재변환 백필 상태 조회 / 시작 |
| `POST` | `/api/geocode/backfill/stop` | 한글 주소 재변환 백필 중지 |
| `GET` | `/api/export` | 결정적 원본 `csv` / `json` 다운로드 (`X-Content-SHA256` 헤더 포함) |
| `GET` | `/api/evidence/summary` | 기간 내 CSV/JSON/정규화 해시 및 일일 봉인 실시간 검증 요약 |
| `GET` | `/api/evidence/bundle` | 원클릭 증빙 패키지 `.zip` 다운로드 (실시간 TSA 서명 포함) |
| `GET` | `/api/proofs` | 최근 60건 일일 봉인 실시간 무결성 검증 목록 |
| `POST` | `/api/proofs/seal` | 특정 과거 날짜(`day=YYYY-MM-DD`) 수동 RFC 3161 TSA 봉인 |
| `GET`, `POST` | `/api/proofs/backfill` | 과거 미봉인 전체 날짜 일괄 봉인 상태 조회 / 시작 |
| `POST` | `/api/proofs/backfill/stop` | 과거 전체 일괄 봉인 중지 |
| `GET`, `POST` | `/api/shares` | 공유 링크 목록 조회 / 생성 |
| `PUT`, `DELETE` | `/api/shares/{id}` | 공유 링크 수정 / 삭제 |

### 공개 위치 공유 API (링크별 선택 비밀번호 인증)
| 메서드 | 경로 | 설명 |
| :--- | :--- | :--- |
| `GET` | `/api/sharing/{slug}` | 공유 메타 정보 조회 (`visit=1` 시 조회수 증가) |
| `POST` | `/api/sharing/{slug}/unlock` | 비밀번호 검증 및 공유 전용 `HttpOnly` 쿠키 발급 |
| `GET` | `/api/sharing/{slug}/live` | 최신 위치(및 `trail=true` 시 최근 경로) 조회 — Wi-Fi/IP 제거 |
| `GET` | `/api/sharing/{slug}/timeline` | 허용된 기간 내 타임라인 조회 — Wi-Fi/IP/source 제거 |
| `GET` | `/api/sharing/{slug}/days` | 허용된 기간 내 활성 일자 목록 (`history`/`live_and_history`) |
| `GET` | `/api/sharing/{slug}/places` | `allow_advanced_layers && show_places`인 경우에만 Wi-Fi 규칙을 제거한 장소 반경 목록 반환 |

---

## 7. 핵심 데이터 흐름

1. **수신(Ingest)**: OwnTracks 앱 → `POST /api/v1/owntracks/points?api_key=...` → 토큰 상수 시간 비교 → `ExtractExternalIP`로 공인 외부 IP 추출 + 서버 `received_at` UTC 기록 → `devices` / `wifi_networks` / `points` 저장(중복 좌표·시각 필터 포함).
2. **조회(Timeline)**: 브라우저 → `GET /api/timeline` → `points` 기간 조회 → `engine.BuildTimeline`(매칭 → 필터 → 스파이크 보정 → 체류 합치기/AutoStay) → `geocode_cache` 배치 결합 + Photon 250ms 보강 → 지도/사이드바/표 렌더링.
3. **일일 봉인(Auto-Sealing)**: 매일 `TZ` 기준 `AUTO_TSA_TIME`(기본 `00:05`)에 전일 정규화 포인트 JSON의 SHA-256 + 직전 봉인 해시(`prev_manifest_sha256`)로 `manifest.json` 생성 → 무료 RFC 3161 TSA에 32바이트 해시만 전송 → `.tsr` 영수증과 함께 `daily_proofs` 저장. 실패 시 15분 간격 재시도.
4. **공유(Sharing)**: 열람자 `/sharing/:slug` 접속 → 메타 조회 → (필요 시) `unlock`으로 PBKDF2 검증 후 서명 쿠키 획득 → `live`/`timeline`/`places` 조회 시 민감 필드(Wi-Fi SSID/BSSID, 외부 IP, `source`)가 서버에서 제거된 상태로 반환.
