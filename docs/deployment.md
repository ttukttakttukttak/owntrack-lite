# Docker 배포 및 운영 가이드

OwnTrack Lite는 단일 Docker 컨테이너로 배포·운영하는 것을 기준으로 설계되었습니다.

---

## 1. 빠른 시작 (GHCR 이미지 사용 — 권장)

`main` 브랜치 또는 `v*` 태그에 푸시하면 GitHub Actions가 `go vet`·`go test` 실행 후 `linux/amd64` · `linux/arm64` 멀티 아키텍처 이미지를 `ghcr.io/ttukttakttukttak/owntrack-lite:latest`에 자동 빌드·푸시합니다.

```bash
git clone https://github.com/ttukttakttukttak/owntrack-lite.git
cd owntrack-lite

cp docker-compose.example.yaml docker-compose.yaml
cp .env.example .env

# 강력한 시크릿 생성 후 .env에 입력
openssl rand -hex 24
chmod 600 .env

# 컨테이너 실행 및 헬스체크 확인
docker compose up -d
docker compose logs -f --tail 50
curl -s http://127.0.0.1:8080/api/health
```

### 소스에서 직접 빌드해서 실행

```bash
# docker-compose.yaml에서 `build:` 블록 주석 해제 후 실행
docker compose up -d --build
```

---

## 2. 환경변수 전체 명세

| 변수명 | 기본값 | 설명 |
| :--- | :--- | :--- |
| `OWNTRACK_IMAGE` | `ghcr.io/ttukttakttukttak/owntrack-lite:latest` | `docker-compose.yaml`에서 사용할 컨테이너 이미지 |
| `OWNTRACK_PORT` | `8080` | 호스트 바인딩 포트 (`${OWNTRACK_PORT}:8080`) |
| `LISTEN_ADDR` | `:8080` | 컨테이너 내부 HTTP 리슨 주소 |
| `DB_PATH` | `/data/owntrack.db` | SQLite DB 파일 경로 |
| `TZ` | `Asia/Seoul` | 로그·일일 봉인·기본 시간대 (`IANA` 타임존) |
| `API_TOKEN` | (빈 값) | OwnTracks 수신 인증 토큰. 외부 공개 시 **필수** |
| `AUTH_USER` | (빈 값) | 웹 UI 자체 로그인 아이디 |
| `AUTH_PASS` | (빈 값) | 웹 UI 자체 로그인 비밀번호 (`Argon2id` 해시 권장 / `PBKDF2` 해시 / `:` 구분자 / 평문 호환) |
| `SESSION_SECRET` | (빈 값) | 세션·공유 쿠키 HMAC 서명 키 (미설정 시 설정값 기반 파생 또는 랜덤 생성) |
| `TRUST_PROXY_AUTH` | `false` | 앞단 프록시(Authentik 등)의 `X-authentik-username` / `Remote-User` / `X-Forwarded-User` 헤더를 신뢰할 때만 `true` |
| `PHOTON_URL` | (빈 값) | 선택(불필요): 로컬 Photon 역지오코딩 서버 주소. 미설정 시 기본 Nominatim으로 자동 동작 |
| `NOMINATIM_URL` | `https://nominatim.openstreetmap.org` | 선택: 한글 역지오코딩 폴백 서버 URL (셀프호스팅 Nominatim 지정 가능) |
| `DEFAULT_MAX_ACC` | `150` | 기본 GPS 정확도 필터 임계값(m) |
| `AUTO_TSA_TIME` | `00:05` | 일일 자동 RFC 3161 TSA 봉인 시각(`HH:MM`, 24시간제, `TZ` 기준) |
| `DISABLE_AUTO_TSA` | `false` | `true` 설정 시 매일 자동 TSA 봉인 비활성화 |
| `TSA_URL` | (빈 값) | 선택: 사용자 지정 RFC 3161 TSA URL (최우선 시도 후 기본 무료 TSA 폴백) |
| `LOG_INGEST` | `error` | OwnTracks 수신 로그 레벨: `error`(오류만 출력, 기본값) / `info`(간략 1줄, 좌표·Wi-Fi·IP 제외) / `debug`(전체 텔레메트리 + 수신 HTTP 로그 출력) |
| `CORS_ORIGIN` | (빈 값) | 필요 시에만 명시적 Origin 허용 (기본 Same-Origin) |
| `PUID`, `PGID` | 자동 감지 (`10001`) | `/data` 볼륨 접근에 사용할 non-root UID/GID 수동 지정 |
| `GOMEMLIMIT` | `1600MiB` | Go 런타임 소프트 메모리 제한 |

> **팁 (`AUTO_TSA_TIME`)**: 기본값 `00:05`는 자정 직후 늦게 도착하는 전일 `23:59:xx` 포인트를 5분간 기다린 뒤 전일을 봉인합니다. 일일 봉인 실패 시에는 15분 후 자동 재시도합니다.

---

## 3. 볼륨 권한 (Synology NAS / Linux)

`docker-entrypoint.sh`는 기동 시 `/data` 디렉터리 소유자 UID/GID를 자동 감지해 `su-exec`로 non-root 권한으로 강등합니다.

- Synology Btrfs/SMB ACL 환경처럼 POSIX `test -w`가 부정확한 경우를 대비해 실제 파일 생성(`touch`)으로 쓰기 권한을 확인합니다.
- 권한이 부족하면 `/data`와 `owntrack.db`에 대해 `chown`/`chmod`를 자동 시도합니다.
- 특정 UID/GID를 고정하려면 `.env`에 `PUID`, `PGID`를 지정하세요.

---

## 4. 리버스 프록시 및 Authentik 연동

> **주의**: `/api/.*` 전체를 Authentik 예외(`Skip path regex`)로 열지 마세요. 조회·내보내기·관리 API가 모두 `/api/` 아래에 있습니다.

Authentik Proxy Provider(Forward Auth) 사용 시 `Skip path regex`에는 **수신 경로(`POST` 전용)**와, 외부 위치 공유 기능을 사용하는 경우의 공개 경로만 등록하세요.

```regex
^/api/v1/owntracks/points$
^/api/owntracks$
^/pub$
^/sharing/.*
^/api/sharing/.*
^/assets/.*
^/favicon\.svg$
```

- **이중 방어 모드 (권장)**: Authentik 앞단 + `AUTH_USER`/`AUTH_PASS` 설정 + `TRUST_PROXY_AUTH=false`
- **원클릭 SSO 모드**: Authentik 앞단 + `AUTH_USER`/`AUTH_PASS` 설정 + `TRUST_PROXY_AUTH=true` (외부 방화벽에서 컨테이너 직접 포트 접근 차단 필수)

---

## 5. OwnTracks 스마트폰 앱 설정 (HTTP 모드)

1. 모드(Mode): **HTTP**
2. URL: `https://<도메인>/api/v1/owntracks/points?api_key=<API_TOKEN>`
3. 식별 정보: User ID / Device ID(예: `me` / `phone`) 설정
4. Wi-Fi SSID/BSSID 수집을 위해 스마트폰 OS 설정에서 **위치 권한 항상 허용** + **정확한 위치 사용** 활성화

---

## 6. 로컬 Photon 역지오코딩 사이드카 (선택)

Photon은 **선택 사항이며 일반 사용자는 별도로 설치할 필요가 없습니다.** 미설정 상태에서도 기본 OSM Nominatim(`nominatim.openstreetmap.org`, 1.15초 속도 제한)으로 한글 역지오코딩과 SQLite 격자 캐싱이 자동 동작합니다. Photon 컨테이너는 메모리 사용량이 크고 한국 주소는 Nominatim으로 한글 재변환되는 경우가 많으므로, 대량 일괄 지오코딩 등 특수 목적이 있을 때만 별도 컨테이너를 같은 Docker 네트워크에 두고 `PHOTON_URL=http://photon:2322`로 연결하세요.

---

## 7. 업데이트 및 백업·복구

### 이미지 업데이트
```bash
cd owntrack-lite
docker compose pull
docker compose up -d
docker image prune -f
```

### SQLite WAL 온라인 백업 (무중단)
```bash
# 컨테이너 내부/호스트에 sqlite3가 있는 경우
sqlite3 ./data/owntrack.db ".backup './backup-owntrack-$(date +%F).db'"
```

### 안전 복사 백업 (컨테이너 중지)
```bash
docker compose stop owntrack-lite
cp ./data/owntrack.db ./backup-owntrack-$(date +%F).db
docker compose start owntrack-lite
```

> WAL 모드에서는 실행 중인 `owntrack.db`만 단순 복사하면 최신 기록이 `-wal` 파일에 남아 유실될 수 있습니다. 반드시 `.backup` 명령이나 컨테이너 중지 후 복사를 사용하세요.

---

## 8. 트러블슈팅

| 증상 | 원인 및 해결 |
| :--- | :--- |
| 로그에 `attempt to write a readonly database` | `/data` 권한 부족 → `sudo chown -R 10001:10001 ./data` 또는 `.env`에 `PUID`/`PGID` 지정 |
| OwnTracks 앱에서 `401` 또는 HTML 로그인 페이지 반환 | 프록시/Authentik 예외 경로에 수신 경로 누락, 또는 `api_key`가 `API_TOKEN`과 불일치 |
| 자동 봉인이 예상 시각에 실행되지 않음 | 컨테이너 로그의 `[proof] auto-sealer scheduled daily at ...` 라인으로 `TZ`와 `AUTO_TSA_TIME` 확인 (`DISABLE_AUTO_TSA=true` 여부 확인) |
| 주소가 영문으로 섞여 나오거나 비어 있음 | `PHOTON_URL` 연결 상태 확인, 또는 리포트/관리 화면에서 한글 주소 백필 실행 (`/api/geocode/backfill`) |
| 로그 파일 용량이 커짐 | `LOG_INGEST=error`(기본값)로 정상 수신 로그를 끄고, `docker-compose.example.yaml`에 기본 포함된 `json-file` 로그 로테이션(`10m` × 3개)을 유지 |
