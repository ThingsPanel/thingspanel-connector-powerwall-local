# 本地软件验收记录
适用范围：普通 owner-authorized customer 的旧版 Powerwall 2 / Backup Gateway 2 只读能源监测。以下是合成 HTTPS 和 SDK 的本地测试记录，不是实际设备或正式 ThingsPanel 平台验收。

- 正负电力及真实0、光伏能量单位换算、SOC、缺字段/无效数据拒绝；
- 正常 TLS 证书链和主机名验证；错误/空凭据、未信任证书和明文拒绝；管理员单行 DER Base64 证书与紧凑 voucher；不允许租户覆盖信任根；
- 明确403或重复401终止该配置，不自动反复登录；独立角色缺失与故障隔离，离线MQTT有限重试；
- SDK 合成管理认证、发现/绑定/解绑、active/enabled状态条件及旧代任务拒绝；
- 实际隔离 loopback MQTT 软件测试，Go race、vet、双 Linux 编译。未连接真实设备或厂商服务。
- 独立 stock 1.4.10 CI 计划仅用合成 HTTPS 设备和原版 Agent；未执行、未宣称平台通过、正式签名或真机验收。
