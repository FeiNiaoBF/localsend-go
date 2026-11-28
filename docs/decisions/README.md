# 决策记录

一个决定一篇，编号单调递增；已接受的决定不修改，用新记录取代并互相链接。每条记录说明背景、决定、替代方案和后果，不复制整份设计或协议契约。

- [0001 发现阶段 TOFU，传输阶段固定证书指纹](0001-tls-trust-boundaries.md)
- [0002 接收文件先写临时文件，校验后发布](0002-upload-publish-order.md)
- [0003 接收默认关闭，写入授权需要两个显式开关](0003-receive-authorization.md)
- [0004 S6 官方互通按阶段 1 核心范围结项](0004-s6-official-interop-scope.md)
- [0005 设备存活使用公告心跳和 LastSeen 过期](0005-device-liveness.md)
- [0006 接收取消与完成按会话锁和事件锁序列化](0006-receive-terminal-race.md)
- [0007 接收逐次授权的 offer 契约](0007-receive-offer-contract.md)
- [0008 CLI 使用 -ask 进行逐次接收确认](0008-cli-ask.md)

新增记录时复制现有文件的结构，使用下一个编号，并更新本索引。
