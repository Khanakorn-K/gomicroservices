# จากปุ่มจองถึง Catalog เข้าใจ gRPC ผ่านโค้ด Go ของเรา

สมมติลูกค้าเลือกบริการหมายเลข 7 แล้วกดจอง **Booking ต้องรู้ก่อนว่าบริการ 7 มีอยู่จริงไหม** คนที่ตอบคำถามนี้คือ Catalog เพราะ Catalog ดูแลข้อมูลในตาราง `services` ส่วน Booking ดูแลการจองในตาราง `bookings` แม้โปรเจกต์นี้จะใช้ PostgreSQL ตัวเดียวกัน แต่โค้ดจองขอคำตอบผ่านเมธอด `CheckServiceExists` ของ Catalog การเรียกเมธอดข้ามโปรเซสแบบนี้คือ RPC

## ตอนเขียนโค้ด ทำอะไรก่อนหลัง

| ขั้น | ทำอะไร | เปิดไฟล์ไหน | เมื่อจบขั้นนี้เราได้อะไร |
|---|---|---|---|
| 1 | เขียน contract | [proto/catalog.proto](proto/catalog.proto) | ทั้งสองฝั่งรู้ชื่อเมธอด ข้อมูลที่ส่ง และข้อมูลที่ตอบ |
| 2 | Generate โค้ด Go จาก contract | [catalog.pb.go](proto/catalog.pb.go) และ [catalog_grpc.pb.go](proto/catalog_grpc.pb.go) | ได้ชนิดข้อมูล Go, server interface และ client ที่เรียกเมธอดได้ |
| 3 | Implement เมธอด | [cmd/catalog/main.go](cmd/catalog/main.go) | Catalog ตอบคำถามได้จากฐานข้อมูล |
| 4 | Register server แล้วเริ่ม Serve | [cmd/catalog/main.go](cmd/catalog/main.go) | เมื่อมี RPC เข้ามาที่พอร์ต 50051 ตัว gRPC server รู้ว่าจะส่งให้ใครทำ |
| 5 | สร้าง connection และ client | [cmd/booking/main.go](cmd/booking/main.go) | Booking มีตัวเรียก Catalog พร้อมใช้ซ้ำ |
| 6 | เรียก RPC ใน HTTP handler | [cmd/booking/main.go](cmd/booking/main.go) | Booking ใช้คำตอบตัดสินใจว่าจะบันทึกการจองหรือส่ง error |

### 1. เขียน contract จากคำถามที่ต้องตอบ

สำหรับคำถามว่า “บริการนี้มีไหม” ผู้เรียกมีแค่ ID และต้องการคำตอบจริงหรือเท็จ ส่วนที่เกี่ยวข้องในไฟล์ proto จึงเป็นแบบนี้

```proto
service CatalogService {
  rpc CheckServiceExists (CheckServiceRequest) returns (CheckServiceResponse);
}

message CheckServiceRequest {
  int64 service_id = 1;
}

message CheckServiceResponse {
  bool exists = 1;
}
```

เลข `1` คือหมายเลขฟิลด์ที่ Protobuf ใช้ตอนส่งข้อมูล ส่วน ID ของบริการเป็นค่าที่ใส่ตอนเรียก เช่น `service_id = 7` ถ้าคำถามเปลี่ยนเป็น “บริการนี้ชื่ออะไร” คำตอบแบบ boolean ก็ไม่พอ ในไฟล์จริงจึงมีอีกเมธอดชื่อ `GetServiceByID` ที่ตอบทั้ง `id` และ `name`

### 2. Generate เพื่อให้ทั้งสองฝั่งใช้ contract เดียวกัน

เมื่อมี `protoc`, `protoc-gen-go` และ `protoc-gen-go-grpc` ใน PATH ให้รันจาก root ของ repo หลังแก้ไฟล์ proto

```sh
protoc --go_out=. --go_opt=paths=source_relative \
  --go-grpc_out=. --go-grpc_opt=paths=source_relative \
  proto/catalog.proto
```

เปิด `proto/catalog.pb.go` แล้วหา `CheckServiceRequest` จะเห็นว่า `service_id` กลายเป็นฟิลด์ Go ชื่อ `ServiceId` จากนั้นเปิด `proto/catalog_grpc.pb.go` แล้วหา `NewCatalogServiceClient` กับ `RegisterCatalogServiceServer` ชื่อเหล่านี้มาจากชื่อ service ใน contract ส่วน SQL ต้องเขียนเองในขั้นถัดไป

### 3. Implement ให้ Catalog ตอบได้จริง

ใน Catalog มี struct ชื่อ `catalogServer` ที่ฝัง `catalogpb.UnimplementedCatalogServiceServer` และถือ connection pool ของ PostgreSQL เมธอด `(*catalogServer).CheckServiceExists` รับ request และคืน response ตามชนิดที่ generate มา อ่านตัวเมธอดตามลำดับนี้

1. `req.GetServiceId()` ดึง ID ที่ Booking ส่งมา
2. `SELECT EXISTS (SELECT 1 FROM services WHERE id = $1)` ตรวจว่าเจอแถวหรือไม่ แล้ว `Scan(&exists)` เก็บคำตอบ
3. ถ้า query สำเร็จ ให้คืน `&catalogpb.CheckServiceResponse{Exists: exists}, nil` แม้จะไม่เจอบริการก็ยังเป็นการตอบสำเร็จ โดยค่า `Exists` เป็น `false` ถ้า query ล้มเหลวจึงคืน error

### 4. Register ให้ request วิ่งถึง implementation

ดูท้าย `main()` ของ Catalog โค้ดหลักมีสามบรรทัดนี้

```go
grpcServer := grpc.NewServer()
catalogpb.RegisterCatalogServiceServer(grpcServer, &catalogServer{pool: pool})
// ในโปรเจกต์จริง Serve ทำงานใน goroutine เพื่อให้ HTTP ฟังอีกพอร์ตได้พร้อมกัน
grpcServer.Serve(lis)
```

**Implement** คือเขียนว่าเมธอดทำงานอย่างไร ส่วน **register** คือส่ง instance ที่ทำงานนั้นให้ gRPC ผูกเข้ากับชื่อ service แล้ว `Serve(lis)` จึงรับสายผ่าน listener ที่สร้างด้วย `net.Listen("tcp", ":50051")` โปรเซส Catalog เดียวกันยังเปิด HTTP ที่พอร์ต 8080 สำหรับดูและเพิ่มบริการ

### 5. ที่ Booking สร้าง client ครั้งเดียว

```go
conn, err := grpc.NewClient("localhost:50051",
    grpc.WithTransportCredentials(insecure.NewCredentials()))
if err != nil {
    log.Fatal(err)
}
defer conn.Close()
catalogClient := catalogpb.NewCatalogServiceClient(conn)
```

ตรงที่มักเรียกว่า “register client” ในโปรเจกต์นี้คือการ **สร้าง client** ด้วย `NewCatalogServiceClient(conn)` โดย `conn` ระบุปลายทาง ส่วน `catalogClient` รู้จักชื่อเมธอดและชนิดข้อมูลจาก contract โค้ดวางส่วนนี้ไว้ก่อนประกาศ HTTP routes จึงใช้ client ตัวเดิมได้หลายคำขอ การสร้าง client สำเร็จยังไม่ยืนยันว่า Catalog ตอบได้ ต้องดูผลตอนเรียก RPC ด้วย

### 6. ตอนลูกค้ากดจอง จึงเรียก RPC

ใน handler ของ `POST /booking` หลังตรวจข้อมูลจาก HTTP แล้ว Booking แปลง ID เป็น gRPC request และกำหนดเวลารอ

```go
ctx, cancel := context.WithTimeout(c.Context(), 2*time.Second)
defer cancel()

resp, err := catalogClient.CheckServiceExists(ctx, &catalogpb.CheckServiceRequest{
    ServiceId: body.ServiceID,
})
```

| ผลที่ Booking ได้ | สิ่งที่ handler ทำ |
|---|---|
| `err != nil` เช่น Catalog ติดต่อไม่ได้ | ตอบ HTTP 503 |
| `err == nil` และ `resp.GetExists() == false` | ตอบ HTTP 400 พร้อมข้อความ `service not found` |
| `err == nil` และ `resp.GetExists() == true` | ไปขั้น INSERT การจองและส่ง event |

## ตอนระบบทำงาน หนึ่งคำขอเดินทางอย่างไร

```mermaid
sequenceDiagram
    participant U as ผู้ใช้
    participant B as Booking :8081
    participant C as Catalog :50051
    participant DB as PostgreSQL
    participant Q as RabbitMQ
    participant N as Notification
    U->>B: HTTP POST /booking
    B->>C: gRPC CheckServiceExists(7)
    C->>DB: SELECT EXISTS ในตาราง services
    DB-->>C: true หรือ false
    C-->>B: CheckServiceResponse
    alt มีบริการ และบันทึกกับส่ง event สำเร็จ
        B->>DB: INSERT INTO bookings
        B->>Q: publish booking.created
        B-->>U: HTTP 201
        Q-->>N: ส่ง event ให้ worker
        N->>N: เขียน log
        N->>Q: Ack
    else ไม่มีบริการ
        B-->>U: HTTP 400
    end
```

Booking **รอคำตอบจาก Catalog** เพราะต้องใช้ตัดสินใจก่อนจอง ส่วน [Notification](cmd/notification/main.go) อ่าน event จาก RabbitMQ เมื่อ worker พร้อม Booking จึงตอบผู้ใช้ได้โดยไม่ต้องรอให้ Notification เขียน log

แผนภาพแสดงกรณีบันทึกและส่ง event สำเร็จ ใน handler ปัจจุบัน `json.Marshal` เขียนทับ `err` จากการ INSERT และยังไม่มีการตรวจ `err` หลัง publish ดังนั้น HTTP 201 เพียงอย่างเดียวยังยืนยันไม่ได้ว่าทั้งสองขั้นสำเร็จ

## ลองต่อเองด้วย GetServiceByID

ใน repo มี contract, generated code, implementation และการ register ของ `CatalogService` ครบแล้วสำหรับเมธอดนี้ ส่วนที่ค้างคือ route ฝึกทำใน Booking ซึ่งเรียก `catalogClient.GetServiceByID()` โดยไม่มี argument และ handler ยังไม่ได้คืนค่า ทำให้ Booking ยัง compile ไม่ผ่าน

**โจทย์** เขียนให้ `GET /bookings/service/7` คืน ID กับชื่อบริการ ลองตอบก่อนว่าในหกขั้นข้างบนต้องกลับไปทำขั้นไหน

**แนวคำตอบ** เริ่มที่ขั้น 6 ได้เลย เพราะ client ตัวเดิมเรียกได้ทุกเมธอดใน `CatalogService` แก้ route เป็น `/bookings/service/:id` อ่าน `c.Params("id")` แล้วแปลงเป็น `int64` ด้วย `strconv.ParseInt` ถ้าแปลงไม่ได้หรือค่าไม่เป็นบวกให้ตอบ 400 จากนั้นสร้าง context ที่มี timeout แบบเดียวกับตัวอย่างจอง แล้วเรียก

```go
resp, err := catalogClient.GetServiceByID(ctx, &catalogpb.GetServiceRequest{
    ServiceId: id,
})
```

ตรวจ `err` ก่อนอ่าน response เมื่อสำเร็จให้ `return c.JSON(fiber.Map{"id": resp.GetId(), "name": resp.GetName()})` สังเกตว่า Catalog ใช้ `SELECT id, name` สำหรับเมธอดนี้ ถ้าไม่พบแถว implementation ปัจจุบันจะคืน error ต่างจาก `CheckServiceExists` ที่ตอบ `false` ได้

**เช็กความเข้าใจ** ถ้าพรุ่งนี้เพิ่ม RPC ใหม่ใน service เดิม ให้เริ่มที่ contract แล้ว generate และ implement เมธอดใหม่ การ register server และการสร้าง client เดิมยังใช้ได้ จากนั้นจึงเพิ่มจุดเรียกเมธอดใน Booking
