# 旧服务路由对照

旧 main.go 显式注册的非根路径去重后共 98 个。新版有 84 个同名入口，另有 14 个未提供。网页地址统一打开管理台。该统计只检查注册关系，行为差异见 [功能核对](OTHER_AUDIT.md)。

在项目根目录使用 `python3 tools/migration.py "$OLD_PROJECT/main.go"` 重新生成。

| 旧地址 | 当前处理 |
| --- | --- |
| `/login` | 专用处理函数 |
| `/login2` | 专用处理函数 |
| `/getUser` | 专用处理函数 |
| `/addAccount` | 专用处理函数 |
| `/deleteAccount` | 专用处理函数 |
| `/getPassword` | 未提供同名入口 |
| `/update` | 未提供同名入口 |
| `/test` | 未提供同名入口 |
| `/pullAnimal` | 动作 `pull-animals` |
| `/diamond` | 动作 `catch-boxes` |
| `/familySign` | 动作 `family-sign` |
| `/sendQrcode` | 未提供同名入口 |
| `/sendQQQrcode` | 未提供同名入口 |
| `/loginByQrcode` | 未提供同名入口 |
| `/setConfig` | 专用处理函数 |
| `/getAllTokens` | 仅账号目录，无凭据 |
| `/hitCandy` | 动作 `hit-candy` |
| `/hitSelfCandy` | 动作 `hit-own-candy` |
| `/getFreeBossCannon` | 动作 `free-cannon` |
| `/attackBoss` | 动作 `attack-help-boss` |
| `/enemy` | 动作 `enemy` |
| `/sonAttackBoss` | 协作 `son-attack-boss` |
| `/oneSonAttackBoss` | 协作 `one-son-attack-boss` |
| `/giftPiece` | 动作 `gift-piece` |
| `/draw` | 动作 `draw` |
| `/helpWorldBeach` | 动作 `help-world-beach` |
| `/helpFriendBeach` | 动作 `help-friend-beach` |
| `/helpMeBeach` | 协作 `help-me-beach` |
| `/procAllPullAnimals` | 动作 `pull-animals` |
| `/policeEnemy` | 动作 `police-enemy` |
| `/procDailyTask` | 动作 `run-daily` |
| `/makeFriendGift` | 协作 `friend-gift` |
| `/procMakeFriendGift` | 协作 `family-gifts` |
| `/procExchangeDaily` | 动作 `exchange-daily` |
| `/refreshCandyTree` | 动作 `refresh-candy` |
| `/enterGoldMine` | 动作 `refresh-boxes` |
| `/useMiningItem5000` | 动作 `mine` |
| `/getMiningScoreReward` | 动作 `claim-mining-rewards` |
| `/queryfamilyId` | 专用处理函数 |
| `/queryfamilyId2` | 专用处理函数 |
| `/setPullRowsCount` | 专用处理函数 |
| `/setFamilyCount` | 专用处理函数 |
| `/throwDice` | 动作 `throw-dice` |
| `/getMailPrize` | 动作 `claim-mail` |
| `/getMailPrizeWithEnergy` | 动作 `claim-energy-mail` |
| `/getBossPrize` | 动作 `claim-boss-rewards` |
| `/singleBossAttack` | 动作 `single-boss-attack` |
| `/setPiece` | 动作 `set-piece` |
| `/sixEnergy` | 动作 `six-energy` |
| `/attackMyBoss` | 动作 `attack-own-boss` |
| `/makeFriendAttackMyBoss` | 协作 `friend-attack-boss` |
| `/listFriendBossCannon` | 动作 `friend-boss-cannon` |
| `/beachHelp` | 动作 `beach-help` |
| `/useShovel` | 动作 `use-shovels` |
| `/getBeachLineRewards` | 动作 `claim-beach` |
| `/setRunner` | 专用处理函数 |
| `/buildUp` | 动作 `build-up` |
| `/openSteamBox` | 动作 `open-steam-box` |
| `/setPullRows` | 专用处理函数 |
| `/addFirewood` | 动作 `add-firewood` |
| `/exchangeRiceCake` | 动作 `exchange-all-events` |
| `/exchangeRiceCake2` | 动作 `exchange-rice-energy` |
| `/exchangeXmas` | 动作 `exchange-xmas` |
| `/exchangeBeachReward` | 动作 `exchange-beach` |
| `/searchRiceCake` | 动作 `search-rice-cake` |
| `/makeRiceCake` | 动作 `make-rice-cake` |
| `/getLabaPrize` | 动作 `laba-bowl` |
| `/unlockWorker` | 动作 `unlock-workers` |
| `/searchFamily` | 专用处理函数 |
| `/searchFamily2` | 专用处理函数 |
| `/getUserInfo` | 动作 `user-info` |
| `/getFamilyEnergy` | 动作 `family-energy` |
| `/updateUserData` | 动作 `update-user-data` |
| `/getFamilyDayTask` | 动作 `claim-family-day-task` |
| `/cancelFamilyRob` | 动作 `cancel-pull` |
| `/getTodayAnimal` | 动作 `today-animal` |
| `/familyReward` | 动作 `claim-guild-rewards` |
| `/playLuckyWheel` | 动作 `play-wheel` |
| `/allBeachHelp` | 协作 `all-beach-help` |
| `/commonReq` | 未提供同名入口 |
| `/doneUserPiece` | 动作 `piece-status` |
| `/getServerURL` | 专用处理函数 |
| `/getZoneToken` | 未提供同名入口 |
| `/checkToken` | 动作 `check-online` |
| `/restart` | 未提供同名入口 |
| `/wechatAPI/sendMsg` | 未提供同名入口 |
| `/ctrl.html` | 打开新版管理台 |
| `/police.html` | 打开新版管理台 |
| `/jquery-2.1.1.min.js` | 未提供同名入口 |
| `/favicon.ico` | 未提供同名入口 |
| `/userInfo.html` | 打开新版管理台 |
| `/familyEnergy.html` | 打开新版管理台 |
| `/familyBossCannon.html` | 打开新版管理台 |
| `/familyDayTask.html` | 打开新版管理台 |
| `/maolaile.html` | 打开新版管理台 |
| `/cat_demo.html` | 未提供同名入口 |
| `/getServerLogs` | 专用处理函数 |
| `/delServerLogs` | 未提供同名入口 |

## 旧版第二监听端口

现统一挂载在管理台端口，管理请求需登录并携带 X-Owner-ID。按当前主账号限定范围。

| 旧地址 | 当前处理 |
| --- | --- |
| `/pub/adminLogin` | 未提供 |
| `/usr/logout` | POST，退出当前浏览器会话 |
| `/pub/login` | POST，使用当前游戏账号登录 |
| `/pub/update` | 未提供 |
| `/usr/pullAnimal` | 动作 `pull-animals` |
| `/usr/diamond` | 动作 `catch-boxes` |
| `/usr/familySign` | 动作 `family-sign` |
| `/pub/loginByQrcode` | 未提供 |
| `/usr/getAllTokens` | 当前主账号的账号编号及名称 |
| `/usr/hitCandy` | 动作 `hit-candy` |
| `/usr/attackBoss` | 动作 `attack-help-boss` |
| `/usr/draw` | 动作 `draw` |
| `/usr/getBossPrize` | 动作 `claim-boss-rewards` |
| `/usr/singleBossAttack` | 动作 `single-boss-attack` |
| `/usr/setPiece` | 动作 `set-piece` |
| `/usr/attackMyBoss` | 动作 `attack-own-boss` |
| `/usr/setPullRows` | 拉取行设置 |
| `/usr/searchFamily` | 对方公会名称、编号、刷新时间和双方动物统计 JSON |
| `/usr/familyReward` | 动作 `claim-guild-rewards` |
| `/adm/status` | 当前主账号的任务及队列统计 |

## 游戏命令静态对照

旧文件中扫描到 119 个命令候选，其中 3 个在新版 internal 的非测试源码中没有同名字符串。仅扫描网址参数和 cmd 字符串相邻的字面量，动态拼接和不可达代码需人工核对。同名字符串不能证明调用路径、参数、消耗或结果一致。

| 命令 | 复核说明 |
| --- | --- |
| `applyFriend` | 未发现有效调用 |
| `deleteMail` | 未发现有效调用，旧调用已注释 |
| `recvFriendEnergy` | 未发现有效调用，另有一键好友能量 |
