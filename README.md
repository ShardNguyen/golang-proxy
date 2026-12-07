# golang-proxy

Một reverse proxy kèm cache kiểu CDN, viết gọn để học. Dùng [gin](https://github.com/gin-gonic/gin), `net/http/httputil`, Postgres và Redis. Code có `TODO(ex-N)` cố tình để trống cho bạn tự làm.

```
  CONTROL PLANE (127.0.0.1:9090)               DATA PLANE (:8080, chạy bao nhiêu con cũng được)

  operator ─▶ UI ─▶ API (internal/admin)        client
                     │ ① lưu route                 │
                     ▼                             ▼
                 Postgres (nguồn sự thật)    match → fromLocal → fromShared → fromOrigin ─▶ origin
                     │ ② publish                       L1: RAM     L2: Redis
                     ▼                             ▲
                 Redis ─ snapshot proxy:routes ────┤ Sync (internal/edge/sync.go):
                       └ pub/sub  proxy:events ────┘ reload route, purge L1
```

- **Control plane API** (`internal/admin`) cho người vận hành thêm/xoá route và purge cache. Route lưu trong **Postgres**.
- **Control plane UI** (`internal/ui`) là một trang HTML, chỉ gọi đúng các API trên. Không có logic riêng.
- **Data plane** (`internal/edge`) nhận traffic thật. Edge **không bao giờ** đọc Postgres: nó lấy route từ Redis, nên DB chết thì site vẫn chạy.
- **Edge báo danh**: mỗi 2s edge ghi heartbeat (URL + route đã nạp) vào hash Redis `proxy:edges`. Admin đọc qua `GET /api/edges` để UI hiện edge nào đang online; chỉ để xem, không có gì route theo nó.
- **Cache 2 tầng**: L1 nằm trong RAM của từng edge (nhanh, mỗi edge một bản). L2 là Redis, dùng chung. Header `X-Cache` cho biết câu trả lời đến từ đâu: `HIT-LOCAL`, `HIT-SHARED`, `MISS` hoặc `BYPASS`.

## Chạy thử

Cách nhanh nhất: mọi thứ chạy trong Docker, build từ chính repo này (`Dockerfile` + `docker-compose.yml`).

```sh
make up      # build image, chạy postgres, redis, origin, admin, edge1 :8080, edge2 :8081
make demo    # thêm route "/" -> http://origin:9000, rồi gọi 3 lần:
             #   localhost:8080/hello  X-Cache: MISS        ~300ms, origin nhận request
             #   localhost:8080/hello  X-Cache: HIT-LOCAL   ~1ms, lấy từ RAM của edge này
             #   localhost:8081/hello  X-Cache: HIT-SHARED  edge kia chưa có L1, lấy từ Redis
make logs s=edge1   # xem log một service
make down           # dừng và xoá hết, không giữ dữ liệu
```

UI ở http://127.0.0.1:9090. Mỗi route hiện URL để gọi qua từng edge và upstream mà edge chuyển tới; bảng "Edges online" cho biết edge nào đang chạy và đã nạp route nào. `make` không tham số liệt kê mọi lệnh.

Thử với một site thật: thêm route prefix `/react` → upstream `https://coreui.io`, rồi mở http://localhost:8080/react/docs/. Edge giữ nguyên path, nên nó gọi `https://coreui.io/react/docs/`; lần sau `X-Cache` sẽ là `HIT-LOCAL`.

Khi sửa code và muốn chạy bằng `go run`, chỉ bật Postgres và Redis trong Docker:

```sh
make deps                        # Postgres :5432 + Redis :6379
go run ./cmd/origin              # terminal 1: origin giả, chậm 300ms
go run ./cmd/admin               # terminal 2: control plane, mở http://127.0.0.1:9090
go run ./cmd/edge                # terminal 3: edge :8080
go run ./cmd/edge -addr :8081    # terminal 4 (tuỳ chọn): edge thứ hai, tự báo URL localhost:8081

curl -X POST 127.0.0.1:9090/api/routes -d '{"prefix":"/","upstream":"http://localhost:9000","cache_ttl":60}'
curl -i localhost:8080/hello
curl -X POST '127.0.0.1:9090/api/cache/purge?prefix=/hello'   # xoá L2, báo mọi edge xoá L1
```

Chú ý upstream: trong Docker, edge gọi origin bằng tên service (`http://origin:9000`); với `go run`, edge chạy trên máy bạn nên dùng `http://localhost:9000`. Sai chỗ này edge sẽ trả 502. Trong Docker, mọi edge đều nghe :8080 bên trong container nên compose truyền `-url http://localhost:808x` để UI hiện đúng địa chỉ trên máy bạn.

Test: `make test` (gofmt, `go vet`, `go test -race`). Không cần Docker: Redis được giả bằng miniredis, test Postgres chỉ chạy khi có `DATABASE_URL`.

## Đọc code theo thứ tự này

1. `internal/storage/storage.go`: kiểu dữ liệu (`Route`, `Entry`) và hai interface `RouteRepository`, `Cache`. Mọi package khác chỉ phụ thuộc vào đây.
2. `internal/storage/memory`, `rediscache`, `postgres`: ba cách cài đặt các interface trên (RAM, Redis, SQL).
3. `internal/bus/bus.go`: control plane báo cho edge qua Redis (snapshot + pub/sub); edge báo danh lại qua heartbeat.
4. `internal/edge/edge.go` rồi `chain.go`: cả flow của một request, 4 bước, đọc từ trên xuống.
5. `internal/edge/policy.go`: cái gì được cache, key là gì, giữ bao lâu.
6. `internal/edge/sync.go`: edge nghe control plane thế nào, mất kết nối thì sao, và `Heartbeat`.
7. `internal/admin`: API, validate input, publish thay đổi.
8. `internal/ui/index.html`, rồi `cmd/*/main.go`: nối mọi thứ lại.

## Bài cho ứng viên

Mở [`docs/guide.html`](docs/guide.html) trong trình duyệt. File có sơ đồ, giải thích từng phần code, 22 câu trắc nghiệm kèm hint (không có đáp án) và 10 bài thực hành.

**Lý thuyết.** Chọn đáp án trong guide, bấm **Copy câu trả lời**, dán vào [`ANSWERS.md`](ANSWERS.md) và viết cột "Vì sao". Mở PR tên `theory: <tên bạn>`.

**Thực hành.** Mỗi bài làm như một task thật:

1. Tạo issue từ template **Exercise**: ghi bạn hiểu đề thế nào và định làm ra sao.
2. Tạo branch `ex-<số>-<tên-ngắn>`, ví dụ `ex-3-max-age`.
3. Tìm chỗ cần sửa: `grep -rn 'TODO(ex-3)' .`. Bài 1–8 có sẵn một test đang `t.Skip("TODO(ex-<số>)...")`: xoá dòng `t.Skip` rồi làm cho test pass. Được thêm test, không được sửa test cho dễ qua.
4. Mở PR với `Closes #<số issue>`. PR phải qua `go vet ./...` và `go test -race ./...`.

Một PR chỉ làm một bài. Bài 9 không test tự động được: ghi cách bạn thử tay trong PR. Bài 10 bạn tự viết test.
