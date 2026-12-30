CREATE TABLE IF NOT EXISTS `boss_list` (
  owner_id INT UNSIGNED NOT NULL DEFAULT 0,
  KEY owner_boss (owner_id,boss_id),
  `id` int(11) unsigned NOT NULL AUTO_INCREMENT,
  `boss_id` varchar(40) DEFAULT NULL,
  `hp` int(11) DEFAULT '5000' COMMENT '血量',
  `state` tinyint(2) DEFAULT '1' COMMENT '1=正常 2=删除 3=执行中',
  `create_time` timestamp NULL DEFAULT CURRENT_TIMESTAMP,
  `update_time` timestamp NULL DEFAULT NULL ON UPDATE CURRENT_TIMESTAMP,
  PRIMARY KEY (`id`)
) ENGINE=InnoDB AUTO_INCREMENT=0 DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS `config` (
  `owner_id` INT UNSIGNED NOT NULL DEFAULT 0,
  `id` int(10) unsigned NOT NULL AUTO_INCREMENT,
  `conf_name` varchar(255) NOT NULL DEFAULT '',
  `conf_key` varchar(255) NOT NULL DEFAULT '',
  `conf_value` varchar(800) NOT NULL DEFAULT '',
  PRIMARY KEY (`id`),
  UNIQUE KEY `owner_conf_key` (`owner_id`,`conf_key`)
) ENGINE=InnoDB AUTO_INCREMENT=0 DEFAULT CHARSET=utf8;

CREATE TABLE IF NOT EXISTS `tokens` (
  `owner_id` INT UNSIGNED NOT NULL,
  KEY `owner_accounts` (`owner_id`,`id`),
  `id` int(10) unsigned NOT NULL AUTO_INCREMENT,
  `name` varchar(255) COLLATE utf8mb4_unicode_ci DEFAULT NULL,
  `token` text COLLATE utf8mb4_unicode_ci NOT NULL,
  `serverURL` varchar(255) COLLATE utf8mb4_unicode_ci DEFAULT NULL,
  `zoneToken` text COLLATE utf8mb4_unicode_ci DEFAULT NULL,
  `pull_rows` varchar(80) COLLATE utf8mb4_unicode_ci DEFAULT '1,2,3,4,5,6',
  `init_animals` varchar(500) COLLATE utf8mb4_unicode_ci DEFAULT NULL,
  `all_animals` text COLLATE utf8mb4_unicode_ci,
  `password` text DEFAULT NULL,
  `beach_runner` int(11) DEFAULT '0',
  `add_firewood_types` varchar(10) COLLATE utf8mb4_unicode_ci DEFAULT '2,3',
  `hit_boss_nums` int(11) DEFAULT '5' COMMENT '打龙的炮弹',
  `update_time` timestamp NULL DEFAULT NULL ON UPDATE CURRENT_TIMESTAMP COMMENT '更新时间',
  `create_time` timestamp NULL DEFAULT CURRENT_TIMESTAMP,
  `state` tinyint(4) DEFAULT '1',
  `follow_uids` varchar(255) COLLATE utf8mb4_unicode_ci DEFAULT NULL COMMENT '跟随拉动物',
  `familyId` varchar(255) COLLATE utf8mb4_unicode_ci DEFAULT NULL COMMENT '公会id',
  `draw_status` int(11) DEFAULT NULL COMMENT '摇能量状态',
  `attack_sub_id` int(10) DEFAULT NULL COMMENT '攻击小号的岛',
  `is_show` tinyint(4) NOT NULL DEFAULT '1' COMMENT '1=显示 0=不显示',
  `proxy_addr` varchar(80) COLLATE utf8mb4_unicode_ci DEFAULT NULL COMMENT '代理地址',
  PRIMARY KEY (`id`)
) ENGINE=InnoDB AUTO_INCREMENT=0 DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;
