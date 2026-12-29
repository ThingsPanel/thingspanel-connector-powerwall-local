# Tesla Powerwall 本地能源监测

面向兼容旧版 Backup Gateway 2 的免费本地能源监测。无需调用 Tesla Fleet 云接口，通过设备所有者正常获准的 Gateway 局域网客户接口，采集电网、光伏和电池能源数据。

## 支持范围

仅限正常 customer HTTPS 读取接口仍可用的旧版 Powerwall 2 / Backup Gateway 2。具体固件须确认支持该接口；不适用于 Powerwall 1/3、新版 Tesla App 配对接口或 Fleet 云接口。本插件不控制储能、电网或备用电量设置，也不访问 Powerwall 与 Gateway 之间的内部通信。

## 监测数据

| 设备角色 | 监测字段 |
|---|---|
| 电网 | 电网功率（W，保留 Gateway 原始正负值） |
| 光伏 | 光伏功率（W）、光伏累计输出电量（kWh，设备提供时） |
| 电池 | 电池功率（W）、荷电状态（SOC，0–100%） |

真实零值正常采集。只发现读数有效的角色；电池 SOC 不可用时，该电池角色离线，其他可用角色仍继续监测。采集时间采用插件实际接收时间。

## 安装与使用

插件进入 ThingsPanel 1.4.10 兼容目录后：

1. 由运维填写安装配置：`POWERWALL_ALLOWED_CIDRS` 为明确获准的 Gateway 目标网络（不得使用 /0），`POWERWALL_GATEWAY_CA_B64` 为经独立可信流程核验的一张 DER X.509 证书的单行标准 Base64（最多8192字符，不输入私钥）。没有默认设备目标；按需安装，容器采用 UID:GID 65534:65534，每10秒刷新绑定。
2. 在服务接入点填写 Gateway HTTPS 地址、稳定站点标识、设备所有者实际授权的 customer 邮箱及密码、采集周期（至少15秒）。HTTPS 地址必须匹配证书的主机名/IP SAN；不得关闭 TLS 校验、使用默认密码或绕过鉴权。证书仅由运维安装时配置，接入点不得覆盖，总长度须在999字符内。
3. 选择发现的计量角色并绑定设备，即可查看实时及历史数据。401 会话失效最多重登一次；明确拒绝后停止该配置的自动登录，须使用新获准配置恢复。运维须避免在日志中记录包含接入凭据的完整查询地址。

接入配置示例（不是实际凭据）：

```json
{"endpoint":"https://gateway.example.invalid","site_id":"gateway-site-01","email":"approved-customer@example.invalid","password":"设备所有者实际授权提供的密码","interval_seconds":30}
```

## 许可与资料

ThingsPanel 自研部分采用 [Apache-2.0](LICENSE)，详见 [许可范围](LICENSE_SCOPE.md) 与第三方通知。独立实现参考固定 MIT 的 [evcc](https://github.com/evcc-io/evcc/blob/458a0261dd771587cf944ce4dc2971eade9f9942/meter/powerwall.go) 与 [go-powerwall v0.3.0](https://github.com/andig/go-powerwall/tree/v0.3.0)。另见 Tesla [Backup Gateway 2 数据表](https://www.tesla.com/sites/default/files/pdfs/powerwall/Backup_Gateway_2_Datasheet_en_GB.pdf) 与 [Powerwall 2 用户手册](https://energylibrary.tesla.com/docs/Public/EnergyStorage/Powerwall/2/OwnerManual/en-uk/GUID-9C705E03-0BBE-4D6A-8CC8-E3810B65A5E9.html)。本插件不代表 Tesla 官方认证；兼容边界和验证结果见 [兼容范围](docs/legacy-customer-review.md) 与 [验收记录](docs/acceptance.md)。
