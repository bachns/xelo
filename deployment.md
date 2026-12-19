# Triển khai XELO trên Coolify

Hướng dẫn tạo XELO trên giao diện web của Coolify (4.7) theo một trong hai cách: **Docker Image** hoặc **Docker Compose**.
Cả hai đều chạy image dựng sẵn `ghcr.io/bachns/xelo`; Coolify chỉ tải về chạy, không build.

> Các địa chỉ dưới đây là ví dụ: `logs.example.com` (XELO), `sso.example.com` (Keycloak), `192.0.2.x` (Redpanda).
> Thay bằng giá trị thật khi nhập vào Coolify, và **không commit giá trị thật**, vì repo này công khai.

- [1. Chọn cách nào](#1-chọn-cách-nào)
- [2. Chuẩn bị chung](#2-chuẩn-bị-chung)
- [3. Cách A: Docker Image](#3-cách-a-docker-image)
- [4. Cách B: Docker Compose](#4-cách-b-docker-compose)
- [5. Kiểm tra sau khi deploy](#5-kiểm-tra-sau-khi-deploy)
- [6. Cập nhật và quay lại bản cũ](#6-cập-nhật-và-quay-lại-bản-cũ)
- [7. Xử lý sự cố](#7-xử-lý-sự-cố)

## 1. Chọn cách nào

| | A. Docker Image | B. Docker Compose |
| :--- | :--- | :--- |
| Loại trong Coolify | Application | Service |
| Cấu hình | nhập ở nhiều trang | gần như gọn trong một file, dễ dựng lại |
| Khi cập nhật | bản mới chạy ổn mới tắt bản cũ | gián đoạn vài giây |
| Quay lại bản cũ | có trang *Rollback* | đổi biến `XELO_TAG` |

**Nên dùng A** cho bản chính thức, vì XELO chỉ có một container. **B** hợp khi dựng môi trường thử hoặc chạy kèm dịch vụ khác.

XELO không lưu dữ liệu xuống đĩa nên không cần volume dữ liệu. Phiên đăng nhập nằm trong bộ nhớ: với cả hai cách,
mọi người phải đăng nhập lại sau mỗi lần deploy.

## 2. Chuẩn bị chung

### 2.1. Image

Mỗi lần merge vào `main`, GitHub Actions chạy test rồi đẩy image lên GHCR với hai thẻ: `latest` và mã commit đầy đủ (40 ký tự).
Image công khai, máy chủ không cần đăng nhập để tải.

Lấy mã của bản mới nhất đã có image:

```bash
gh run list -R bachns/xelo -w image.yml -b main -s success -L 1 --json headSha -q '.[0].headSha'
```

Nên dùng mã commit thay cho `latest`, để luôn biết bản nào đang chạy.

### 2.2. Mạng và tên miền

- Máy người dùng phải phân giải được tên miền của XELO về máy chủ Coolify, qua DNS hoặc file hosts.
- Container phải kết nối được tới các broker Redpanda, kể cả những địa chỉ mà broker quảng bá.
- Nếu dùng SSO, **container** phải tự kết nối được tới Keycloak, không chỉ trình duyệt của người dùng.

### 2.3. Keycloak (bỏ qua nếu chỉ dùng mật khẩu)

Tạo client OpenID Connect `xelo`: bật *Client authentication*, chỉ dùng *Standard flow*, PKCE `S256`.

| Mục | Giá trị |
| :--- | :--- |
| Valid redirect URIs | `https://logs.example.com/auth/callback` |
| Valid post logout redirect URIs | `https://logs.example.com/login` |
| Roles của client | `viewer`, gán cho từng người hoặc nhóm được xem log |

Client secret nằm ở tab *Credentials*. Chỉ nhập vào Coolify.

Hai trường hợp cần cấu hình thêm:

| Trường hợp | Docker Image | Docker Compose |
| :--- | :--- | :--- |
| Container không phân giải được tên của Keycloak | `--add-host` ở [bước 2](#3-cách-a-docker-image) | `extra_hosts` |
| Chứng chỉ của Keycloak do CA nội bộ cấp | file mount ở [bước 5](#3-cách-a-docker-image) | `volumes` và `SSL_CERT_DIR` |

### 2.4. Biến môi trường

| Biến | Ví dụ | Ghi chú |
| :--- | :--- | :--- |
| `REDPANDA_BROKERS` | `192.0.2.44:9092,192.0.2.45:9092` | bắt buộc |
| `ALLOWED_TOPICS` | `*` | topic được xem |
| `EXCLUDED_TOPICS` | `_*,connect-*` | topic bị ẩn |
| `DEFAULT_TOPIC` | `app_logs` | topic mở sẵn |
| `AUTH_PASSWORD` | *(bí mật)* | mật khẩu chung. Dùng SSO mà để trống thì tắt đăng nhập bằng mật khẩu |
| `PUBLIC_URL` | `https://logs.example.com` | bắt buộc khi dùng SSO, phải trùng tên miền trong Coolify |
| `OIDC_ISSUER` | `https://sso.example.com/realms/acme` | đặt biến này là bật SSO |
| `OIDC_CLIENT_ID` | `xelo` | |
| `OIDC_CLIENT_SECRET` | *(bí mật)* | |
| `OIDC_ALLOWED_ROLES` | `viewer` | bắt buộc khi dùng SSO |
| `OIDC_NAME` | `ACME SSO` | tên trên nút: "Sign in with ACME SSO" |
| `SSL_CERT_DIR` | `/certs` | chỉ đặt khi dùng CA nội bộ |

Đã bật SSO mà thiếu biến bắt buộc thì XELO không khởi động, log ghi rõ lý do. Danh sách đầy đủ nằm trong [README](README.md#environment-variables).

## 3. Cách A: Docker Image

**Bước 1. Tạo ứng dụng.** Mở project và môi trường → thêm resource → **Docker Image**:

- *Image name:* `ghcr.io/bachns/xelo`
- *Tag:* mã commit lấy ở [2.1](#21-image)

Bấm **Create application**. Chưa bấm Deploy.

**Bước 2. General**

- *Name:* `xelo`
- *Ports exposes:* đổi `80` thành `8080`
- *Port mappings:* để trống
- *Custom Docker options*, chỉ khi container không phân giải được tên của Keycloak:

  ```
  --add-host=sso.example.com:host-gateway
  ```

  `host-gateway` là chính máy chủ Coolify. Nếu Keycloak ở máy khác, thay bằng địa chỉ IP của máy đó.

Bấm **Save**.

**Bước 3. Domains.** Thay tên miền tự sinh bằng `https://logs.example.com`.

**Bước 4. Environment Variables.** Bấm **Developer view**, dán đoạn sau, sửa giá trị rồi lưu. Không dùng SSO thì bỏ `PUBLIC_URL` và các dòng `OIDC_`.

```
REDPANDA_BROKERS=192.0.2.44:9092,192.0.2.45:9092,192.0.2.46:9092
ALLOWED_TOPICS=*
EXCLUDED_TOPICS=_*,connect-*
DEFAULT_TOPIC=app_logs
AUTH_PASSWORD=
PUBLIC_URL=https://logs.example.com
OIDC_ISSUER=https://sso.example.com/realms/acme
OIDC_CLIENT_ID=xelo
OIDC_CLIENT_SECRET=
OIDC_ALLOWED_ROLES=viewer
OIDC_NAME=ACME SSO
```

**Bước 5. Persistent Storage**, chỉ khi dùng CA nội bộ. Chọn **Add file mount**:

- *Destination Path:* `/certs/extra-ca.pem`
- *Content:* chứng chỉ CA gốc dạng PEM

Rồi thêm biến `SSL_CERT_DIR=/certs`. Các CA công cộng vẫn được tin cậy.

**Bước 6. Healthcheck.** Mặc định đang tắt. Bật lên, kiểu HTTP:

| Method | Scheme | Host | Port | Path | Expected code |
| :--- | :--- | :--- | :--- | :--- | :--- |
| `GET` | `http` | `localhost` | `8080` | `/api/health` | `200` |

**Bước 7. Deploy.** Bấm **Deploy**, theo dõi ở *Deployment Logs*, rồi làm [phần 5](#5-kiểm-tra-sau-khi-deploy).

## 4. Cách B: Docker Compose

File `docker-compose.yml` ở gốc repo dùng để build và chạy trên máy cá nhân. Với Coolify, dùng file dưới đây.

**Bước 1. Tạo service.** Mở project và môi trường → thêm resource → **Docker Compose**, dán file sau, sửa giá trị rồi bấm **Create service**:

```yaml
services:
  xelo:
    image: ghcr.io/bachns/xelo:${XELO_TAG:-latest}
    restart: unless-stopped
    environment:
      - 'REDPANDA_BROKERS=192.0.2.44:9092,192.0.2.45:9092,192.0.2.46:9092'
      - 'ALLOWED_TOPICS=*'
      - 'EXCLUDED_TOPICS=_*,connect-*'
      - 'DEFAULT_TOPIC=app_logs'
      - 'AUTH_PASSWORD=${AUTH_PASSWORD:?}'
      # SSO: bỏ từ đây đến OIDC_NAME nếu chỉ dùng mật khẩu
      - 'PUBLIC_URL=https://logs.example.com'
      - 'OIDC_ISSUER=https://sso.example.com/realms/acme'
      - 'OIDC_CLIENT_ID=xelo'
      - 'OIDC_CLIENT_SECRET=${OIDC_CLIENT_SECRET:?}'
      - 'OIDC_ALLOWED_ROLES=viewer'
      - 'OIDC_NAME=ACME SSO'
      # CA nội bộ: bỏ dòng này và khối volumes nếu không cần
      - 'SSL_CERT_DIR=/certs'
    expose: ["8080"]
    # Bỏ nếu container tự phân giải được tên của Keycloak
    extra_hosts: ["sso.example.com:host-gateway"]
    volumes:
      - type: bind
        source: ./certs/extra-ca.pem
        target: /certs/extra-ca.pem
        read_only: true
        content: |
          -----BEGIN CERTIFICATE-----
          (nội dung CA gốc, mỗi dòng thụt vào 10 dấu cách)
          -----END CERTIFICATE-----
    healthcheck:
      test: ["CMD", "wget", "-q", "-O", "/dev/null", "http://127.0.0.1:8080/api/health"]
      interval: 10s
      timeout: 5s
      retries: 5
      start_period: 5s
```

Không thêm `ports:`; proxy của Coolify đi thẳng vào cổng 8080 của container. `content:` là cú pháp riêng của Coolify,
lệnh `docker compose` thông thường không hiểu.

**Bước 2. General.** Đặt *Service name* là `xelo`.

**Bước 3. Environment Variables**

- `AUTH_PASSWORD` và `OIDC_CLIENT_SECRET`: bắt buộc điền. Không ghi hai giá trị này vào file compose.
- `XELO_TAG`: mã commit muốn chạy. Để trống thì dùng `latest`.

**Bước 4. Domains.** Đặt `https://logs.example.com`, trùng với `PUBLIC_URL`.

**Bước 5. Persistent Storage**, chỉ khi dùng CA nội bộ. Kiểm tra `/certs/extra-ca.pem` là file và có đúng nội dung.
Sau khi tạo, sửa CA tại trang này, không sửa trong file compose.

**Bước 6. Deploy.** Bấm **Deploy**, rồi làm phần tiếp theo.

## 5. Kiểm tra sau khi deploy

- Trạng thái trong Coolify là **healthy**.
- `https://logs.example.com/api/health` trả về ok.
- *Runtime Logs* có `password sign-in enabled`. Nếu dùng SSO thì có thêm `SSO sign-in enabled`, và **không có** `SSO server is not reachable yet`.
- Đăng nhập được bằng từng cách đã bật, và thấy log chạy.

Xem bản đang chạy, trên máy chủ Coolify:

```bash
docker ps --filter label=coolify.resourceName=xelo --format '{{.Image}}  {{.Status}}'
```

Nếu đặt tên khác `xelo` trong Coolify, sửa nhãn cho khớp.

## 6. Cập nhật và quay lại bản cũ

Merge vào `main`, chờ GitHub Actions chạy xong, lấy mã commit mới ở [2.1](#21-image), rồi:

| | Docker Image | Docker Compose |
| :--- | :--- | :--- |
| Lên bản mới | *General* → **Image** → đổi **Tag** → **Save** → **Redeploy** | đổi `XELO_TAG` → lưu → **Restart** |
| Quay lại bản cũ | trang **Rollback**, hoặc đổi **Tag** về mã cũ rồi **Redeploy** | đổi `XELO_TAG` về mã cũ → **Restart** |

- Nếu thẻ là mã commit, chỉ bấm Redeploy hay Restart thì vẫn chạy lại đúng bản cũ. Phải đổi thẻ trước.
- Nếu để `latest` với Compose, mở menu cạnh nút Restart và chọn **Restart (pull latest)**.
- Chỉ quay lại được các bản từ `76751a7834e7d2d0274d30f90fd7d03edfc1feb0` trở đi; trước đó chưa có image trên GHCR.

## 7. Xử lý sự cố

| Hiện tượng | Nguyên nhân thường gặp |
| :--- | :--- |
| Tải image báo `manifest unknown` | Sai mã commit, hoặc workflow chưa chạy xong |
| `Bad Gateway`, `no available server` | *Ports exposes* chưa đổi thành `8080`, hoặc container chưa healthy |
| Container tắt ngay khi khởi động | Thiếu biến SSO bắt buộc; xem *Runtime Logs* |
| Log báo `no such host` với tên của Keycloak | Container không phân giải được tên; `--add-host` hoặc `extra_hosts` phải trùng tên trong `OIDC_ISSUER` |
| Log báo `certificate signed by unknown authority` | Chưa gắn CA nội bộ, hoặc thiếu `SSL_CERT_DIR` |
| Keycloak báo `Invalid redirect_uri` | Redirect URI trong client không khớp `PUBLIC_URL` |
| Log báo `has none of the allowed roles` | Tài khoản chưa có vai trò trong `OIDC_ALLOWED_ROLES` |
| Đăng nhập được nhưng không thấy log | Không kết nối được Redpanda, hoặc topic bị `EXCLUDED_TOPICS` ẩn |
| Deploy xong vẫn là bản cũ | Chưa đổi thẻ image |

Khi đổi địa chỉ Keycloak, phải sửa **cả hai** nơi: `OIDC_ISSUER` và `--add-host` (hoặc `extra_hosts`).
