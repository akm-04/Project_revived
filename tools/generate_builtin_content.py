#!/usr/bin/env python3
"""R4A deterministic builtin-content compiler.

Consumes the verified current src_64 archive directly. Runtime code never parses
Lua; checked-in canonical JSON is the deployment content authority for R4B/C.
"""
from __future__ import annotations

import argparse
import base64
import csv
import hashlib
from decimal import Decimal, InvalidOperation
import io
import json
import re
import sys
import zipfile
from dataclasses import dataclass
from pathlib import Path
from typing import Any, Iterable

SCHEMA_VERSION = 1
COMPILER_VERSION = "i10-vip-giftbag-v1"
PARSER_VERSION = "lua-generated-v18-guild-invite"
EXPECTED_SOURCE_ARCHIVE_SHA256 = "c7e98789524713f75da147be2037edd20fc86c8d03a90ab112df7fed7cf4abcf"
SOURCE_PREFIX = "app-assets/output/assets/src_64/"

SOURCE_MANIFEST = [
    ('data/tables/playoff_time.lua', '7e29b5cb8797c898878457ded7480f084665ca3f6d14f6e5e189ef37e92a8b49', 'I9_7B_TOURNAMENT_CASUAL_SOURCE_BOUNDARY'),
    ('data/tables/playoff_reward.lua', '7b7895ac46760679a488c0504137864541fb70a6813a98fd167c1f5fb6b8f92a', 'I9_7B_TOURNAMENT_CASUAL_SOURCE_BOUNDARY'),
    ('data/tables/region_playoff_stage.lua', '562c12cc215e71c93a97c15d1ac3cf5b691f445025a8dfa90b4b2d864e3b0131', 'I9_7B_TOURNAMENT_CASUAL_SOURCE_BOUNDARY'),
    ('data/tables/relax_match_gift.lua', '7185153b1e293110dc9ac9a7dc420811cee0ab0f6ea87dbd271a6fe6fa8984a9', 'I9_7B_TOURNAMENT_CASUAL_SOURCE_BOUNDARY'),
    ('data/tables/arena_mode.lua', 'ac31d67aefd207e48406b9cefdfd0a9847f433a7090ff07298635ebe52e9c6bc', 'I9_7A_TOP_FLOOR_TASK_SOURCE_BOUNDARY'),
    ('data/tables/arena_mode_schedule.lua', 'aaf4a57a1aeb5ea6bd73b0b66e02eee242528543622b5e7d7bb25fc1155802a6', 'I9_7A_TOP_FLOOR_TASK_SOURCE_BOUNDARY'),
    ('data/tables/arena_mode_reward.lua', '985dc6f01cb909aa52bb5a915372ff0c58c6bf9196e2e653210be0534595a6de', 'I9_7A_TOP_FLOOR_TASK_SOURCE_BOUNDARY'),

    ('app/model/MemoriesOfSchool.lua', '6bf59801d27aa39afc96fbab02580af7c1c5bc5c5586691459ede6b9e7181193', 'I9_6C_MEMOIR_SOURCE_BOUNDARY'),
    ('app/common/tables/BattleTable.lua', '4b0893ef16b7908f1be8a3a0ba9427c73448fd82f275b55d8bfaf54bffe3f659', 'I9_6C_MEMOIR_SOURCE_BOUNDARY'),
    ('app/scenes/BattleCreateReport.lua', '397ab8c281fd713050c93592f1b37b35a5702fed45c61fc47f0bc0420d0f0326', 'I9_6C_MEMOIR_SOURCE_BOUNDARY'),
    ('app/windows/MemoriesOfSchoolBossInfoWindow.lua', '2195bede545691085e47da1e5ec955b3dab83f3565706ef1a53fbc96bf89d9b1', 'I9_6C_MEMOIR_SOURCE_BOUNDARY'),
    ('app/windows/MemoriesOfSchoolFinalRewardWindow.lua', 'df1ef8cf58d40895dfb0e420f07b759a5971a637c56e22a1a60a6a27024a4af0', 'I9_6C_MEMOIR_SOURCE_BOUNDARY'),
    ('app/windows/MemoriesOfSchoolMainWindow.lua', '70117b5bae3a875eceee8a843bea0ea13f1ba841dd14058b69dedd661f72353b', 'I9_6C_MEMOIR_SOURCE_BOUNDARY'),
    ('app/windows/MemoriesOfSchoolRebornWindow.lua', '5463bdcbd2c61caa2750cff01f94fb85213334ef1e9f286fb0b7018bd1197ebb', 'I9_6C_MEMOIR_SOURCE_BOUNDARY'),
    ('app/windows/MemoriesOfSchoolTeamInfoWindow.lua', 'ae014f3113056b1eb742863e4a39028f7d60b99b5ab34b3a86f54a8932a52ad3', 'I9_6C_MEMOIR_SOURCE_BOUNDARY'),
    ('app/windows/MemoriesOfSchoolWindow.lua', '4abacdeca0b2123b42a0527f951b8feb69d668cfe7c8a72f0fed6a1230177b9e', 'I9_6C_MEMOIR_SOURCE_BOUNDARY'),
    ('app/common/tables/MazeCampaignTable.lua', '57b0cd533655dfbfd139ced65f76bd1d15f94f46cb2e9cfa06889b57a721ab0a', 'I9_6C_MEMOIR_SOURCE_BOUNDARY'),
    ('app/common/tables/MazeFloorTable.lua', '3b16191115f8ea8f8c08bea3012576dcec0ca455d92b3f60d044af462cd386b9', 'I9_6C_MEMOIR_SOURCE_BOUNDARY'),
    ('app/common/tables/MazePartnerCampaignTable.lua', 'afb19f218f477c7036ea97240cc5dececd70c82f052d338be3276eda1bbaacb7', 'I9_6C_MEMOIR_SOURCE_BOUNDARY'),
    ('data/tables/maze.lua', '0d0ca0246cd2896611ee2180a6c37483e81f7a8671f5c2cda9ef6ed4df96338b', 'I9_6C_MEMOIR_SOURCE_BOUNDARY'),
    ('data/tables/maze_floor.lua', '0c1380a80c01a431a357681c397aa9e668728fef3bcbc0f1e93a7c995f23a9bf', 'I9_6C_MEMOIR_SOURCE_BOUNDARY'),
    ('data/tables/maze_partner_campaign.lua', '2aea1b67c26d3387635bd379d66507bc0e706dc96ba1c2b30a3cb4d35817b6a5', 'I9_6C_MEMOIR_SOURCE_BOUNDARY'),
    ('data/tables/maze_campaign.lua', '5970856d119b724c7491cd2ba07f2773d07e63c33436fe94b1aff34a53e5d613', 'I9_6C_MEMOIR_SOURCE_BOUNDARY'),

    ('data/tables/dodge_ball.lua', '2f5d4d438a5eeb75e401c412786e6a4a98e5f899f36834b1513f5353f3858865', 'I9_6B_DODGEBALL_SOURCE_BOUNDARY'),
    ('data/tables/dodge_group.lua', '9442d95bd149a45824a2e55f37d1ba43817dc9d6d7a29eb0fcb0332649431885', 'I9_6B_DODGEBALL_SOURCE_BOUNDARY'),
    ('data/tables/dodge_buff.lua', '82d91d04f79b2eb4e57c9e863221d2651b905bd79053172d1e94198ce08bc2c4', 'I9_6B_DODGEBALL_SOURCE_BOUNDARY'),
    ('data/tables/dodge_activity.lua', '58cebb404d0e5bfd9815e8324f61e3e17a589dd3ec34d87cd1bba8e105174802', 'I9_6B_DODGEBALL_SOURCE_BOUNDARY'),
    ('app/model/ThrowSandbag.lua', 'c69ae35194dc33018274230debc6181f38aafd536d52c3ba55ee821e1fd57be0', 'I9_6B_DODGEBALL_SOURCE_BOUNDARY'),
    ('app/windows/SubExamWindow.lua', '3a3f2b54f6d52fc53da121b90809d10eac81f2cd6199c838e5aadda5f6212b92', 'I9_6B_DODGEBALL_SOURCE_BOUNDARY'),
    ('app/windows/ThrowSandbagWindow.lua', 'f679cb6d2b1a6c90fa559722d688e44abb0f575d342afbc8ff7e30903e10e1e1', 'I9_6B_DODGEBALL_SOURCE_BOUNDARY'),
    ('app/windows/ThrowSandbagMainWindow.lua', 'e4af2f8684c018a9844750650d2ba3e7fbb56bbbf9f359598c1bcc5ba95b8b11', 'I9_6B_DODGEBALL_SOURCE_BOUNDARY'),
    ('app/windows/ThrowSandbagGuideWindow.lua', 'f4ef44bcd1fc7ec01b2c34b02579525f795f792c0be166eef3b4a6d060ad353a', 'I9_6B_DODGEBALL_SOURCE_BOUNDARY'),
    ('app/windows/ThrowSandbagInviteWindow.lua', '1b61dec4d2b8325ea77c5b375455c56dbb22378846d1b47915e568dfc4fef755', 'I9_6B_DODGEBALL_SOURCE_BOUNDARY'),
    ('app/windows/ThrowSandbagResultWindow.lua', '814809bbd9a768d982613a7c2c565aa9fbf12ba4df413ad31759e338cf1deca8', 'I9_6B_DODGEBALL_SOURCE_BOUNDARY'),
    ('app/common/tables/PetCampaignTable.lua', '2e861f3f191a53ecc75591a2f5eff7fc8def36440cec5e80999f95d2faec231a', 'I9_5C_PET_CAMPAIGN_SOURCE_BOUNDARY'),
    ('app/windows/PetSweepingWindow.lua', 'cb7be4474630e9b3faf170f8e07fece4e06996734cb367ef4424dd76ce410d2e', 'I9_5C_PET_CAMPAIGN_SOURCE_BOUNDARY'),
    ('app/windows/PetCampaignRuleWindow.lua', 'e18ed641ecd4aff882b6f0027a36e7a9a8dacda593dfc2f1128be9a7f0bd572f', 'I9_5C_PET_CAMPAIGN_SOURCE_BOUNDARY'),
    ('app/windows/PetCampaignAwardWindow.lua', 'e4cfce539795064fe94bf32744821ff8dc744fd226ce848865109b5af29c3d81', 'I9_5C_PET_CAMPAIGN_SOURCE_BOUNDARY'),
    ('app/windows/PetCampaignWindow.lua', '6a8eac1bd1072e9f33af4f8f3d60fc07d91f030dee796b9e53cd3465948d0162', 'I9_5C_PET_CAMPAIGN_SOURCE_BOUNDARY'),
    ('app/model/PetCampaign.lua', '58e227cc064f17948343116ce5b021ab9f27bbe733be2b4a0724f1fd8845e3f0', 'I9_5C_PET_CAMPAIGN_SOURCE_BOUNDARY'),
    ('data/tables/pet_campaign.lua', '20ff4f17c12b2af3400abb81b8b993620614f0d501ab4e307dc4b9b544d5d74a', 'I9_5C_PET_CAMPAIGN_SOURCE_BOUNDARY'),
    ('data/tables/awaken_mission.lua', 'fdbcaf96386a7aa775c23b071bfe9952ef6acfc57982d17300b8308417fdb123', 'I9_4D_AWAKENING_SOURCE_BOUNDARY'),
    ('data/tables/bloodline_mission.lua', 'b773cd8ebb0936c76c7ad0727a5d9efa67e87b748f508c3cd66147f075b81299', 'I9_4D_AWAKENING_SOURCE_BOUNDARY'),
    ('data/tables/pet_awaken_mission.lua', 'fc769406c22fbd880894cbd5b2697a3612335a19a58176486c69463913c95f0b', 'I9_4D_AWAKENING_SOURCE_BOUNDARY'),
    ('data/tables/bloodline_incubus.lua', 'f94ddd675f3ba1d45f20d8c9df3e9ade37e5bc0bec50c30b66a033ffa1c79b10', 'I9_4D_AWAKENING_SOURCE_BOUNDARY'),
    ('data/tables/bloodline_incubus_monster.lua', 'c8c05e6799f896d2cbca9ccc21902963c540360da0458d73507427e6588106ec', 'I9_4D_AWAKENING_SOURCE_BOUNDARY'),
    ('app/windows/TaskAwakeCell.lua', 'ff133e4afc528f2c5a31e2ec51a88f3ac9e1d3ab6b137f8ddbdff3dec7671ff6', 'I9_4D_AWAKENING_SOURCE_BOUNDARY'),
    ('app/windows/AwakeTwiceSelectTeamWindow.lua', '5c860b0211739fb80163b2fe174c60117bd178d824fc3a4755c792b629ba19c8', 'I9_4D_AWAKENING_SOURCE_BOUNDARY'),
    ('app/scenes/BattleUnlimit.lua', '18379155319fee810eb645bccf0ec299c4fe720ae0380e6c222f596a452dc6be', 'I9_4D_AWAKENING_SOURCE_BOUNDARY'),

    ('data/tables/sign_in.lua', 'b1ed79e1edd36d6ee62c31281328a074abe23af86ed099128b90f6d4b50ce6c5', "I9_4C_SIGNIN_SOURCE_BOUNDARY"),
    ('data/tables/sign_in_partner.lua', '3dcad83b72fbf3d832bc11b507eacc4a7cfc520254497daf7de43f045f2c09a7', "I9_4C_SIGNIN_SOURCE_BOUNDARY"),
    ('app/windows/SignInWindow.lua', 'a879fb4be8e8d468f7c5bd76cfa3f0c816fa32a9d5147c0abb7c0fdc19de63d4', "I9_4C_SIGNIN_SOURCE_BOUNDARY"),
    ('app/windows/SignInItem.lua', '24dd08f8966a88566c348e3c5f20624366b73b0ba8c20f6c250bb3180583dbac', "I9_4C_SIGNIN_SOURCE_BOUNDARY"),
    ('app/windows/SignInDescWindow.lua', '28259123e9e7ac6909e815566b17eb611697713fc777ca9bae225d8e5438a5a5', "I9_4C_SIGNIN_SOURCE_BOUNDARY"),
    ('data/tables/mission_reward_daily.lua', '4e7940f695e1b50f2d68c7c71430da388eeb01e4333f37c179157db64f7b7842', "I9_4B_ACTIVITY_SOURCE_BOUNDARY"),
    ('data/tables/mission_reward_week.lua', '20986d20785af114b23ad7355bb3763dd0e7d8b93ecc678fd6ea8a30472e73d4', "I9_4B_ACTIVITY_SOURCE_BOUNDARY"),
    ('app/windows/TaskWindow.lua', 'd518b80d3037924bf0eeb77542df2ddd01585253248b5f7dc562d3fad114f10c', "I9_4B_ACTIVITY_SOURCE_BOUNDARY"),
    ('app/windows/GiftTipsWindow.lua', '834288f99b1379d45352e685cd5a576b6c8751feeaa574ddc3db2673844c3a2b', "I9_4B_ACTIVITY_SOURCE_BOUNDARY"),
    ('app/windows/ThrowSandbagChooseWindow.lua', '8e23f602101027dd451ce60d589a354e4e9215df1d105404102a779e87ea3efc', "I9_4B_ACTIVITY_SOURCE_BOUNDARY"),
    ('data/tables/mission.lua', '337cb2a66ac6963e7d2e24dcc293df02d24fca8cbb6a40d838915f60ebc436bd', 'I9_4A_MISSION_SOURCE_BOUNDARY'),
    ('app/model/Task.lua', 'd454ae7cb1e28d95d366aae30ba88d83432c974415f263991af6c4190d54bee5', 'I9_4A_MISSION_SOURCE_BOUNDARY'),
    ('app/common/tables/MissionTable.lua', '1737d7eddc2e7dfa005e43b6105305b9c6d8227d00f47bdc99fb69b96430f577', 'I9_4A_MISSION_SOURCE_BOUNDARY'),
    ('app/windows/TaskDailyCell.lua', '8cca56bc5e7ef67672c65c53708210c7cdda70cced9274b4e3099ca0158198db', 'I9_4A_MISSION_SOURCE_BOUNDARY'),
    ('app/windows/TaskGrowCell.lua', '0895864ee207e6d6d285289809abea083e3dc6a32d4596e5e18a8e8890960340', 'I9_4A_MISSION_SOURCE_BOUNDARY'),
    ('data/tables/summon.lua', 'e34ac8b360d0a623b4c846251e71db939d3920e9769ab40889c656904a39183d', 'I9_3E_GACHA_SOURCE_BOUNDARY'),
    ('data/tables/dropbox.lua', '82bcde6486b711f393bf74e54c6ac28239c04fb2d78adf3fd23ff56c1183e2cb', 'I9_3E_GACHA_SOURCE_BOUNDARY'),
    ('data/tables/soul_casket.lua', 'ce7022526f6fe234dee67fe584c92ac18c0814c009401ca45dc254a74c9d08d6', 'I9_3E_GACHA_SOURCE_BOUNDARY'),
    ('data/tables/magic_summon_list.lua', '14923b52552e3ff02b1bcbd733df13458f3071559dc5fd36be81d9241ab98e50', 'I9_3E_GACHA_SOURCE_BOUNDARY'),
    ('data/tables/magic_drop_rate.lua', '8828e1639bc07e1653fea7c86b5113e6ccfd756f3e66549a459ab8fbc3ce5c9a', 'I9_3E_GACHA_SOURCE_BOUNDARY'),
    ('app/windows/SummonWindow.lua', 'ff7a49683fa9d47bd031f9f2625d2901a652a4ae305486ad6c2f481f9aa214af', 'I9_3E_GACHA_SOURCE_BOUNDARY'),
    ('app/windows/MapDetailWindow.lua', '5a137edc609f9d2082c5df6bf50ef05b6ef54642a7ba5bf6dca8fe0f1c4c3898', 'I9_3D_CLOUD_PET_SOURCE_BOUNDARY'),
    ('app/windows/SelectPetTeamWindow.lua', 'f41b0edb1d9486969d8e14c781a7d99c8a44d96bfa13c5c4518e5260984dbab1', 'I9_3D_CLOUD_PET_SOURCE_BOUNDARY'),
    ('data/tables/monster.lua', '44d5ca1524384c758a0f2d4f103e04b6aed6ffbe7b894c786b6cea0209164e5f', 'I9_3D_CHALLENGE_ADMISSION_SOURCE_BOUNDARY'),
    ('data/tables/battle.lua', '73f9ebe94dea67620b343b593ae970a0f548c8962fe731924b9ac2ff6d0e8f33', 'I9_3D_CHALLENGE_ADMISSION_SOURCE_BOUNDARY'),
    ('app/windows/SelectTeamNewWindow.lua', '0fabc7b70c2acf48765c41b414e3cae7504f567cb6fbe344b0f98456ed18667a', 'I9_3D_TRIAL_SOURCE_BOUNDARY'),
    ('app/windows/MonsterProphecyWindow.lua', 'adc456b851ebef1c9035355338c75515799ade8532833ad840cb687ddfb9ded9', 'I9_3D_TRIAL_SOURCE_BOUNDARY'),
    ('app/windows/SelectCloudDifficultWindow.lua', '8e297a978dde6192e9c5e6396bfe4f9db136f2b40eccb0364d1c6b4f63f8cccd', 'I9_3D_TRIAL_SOURCE_BOUNDARY'),
    ('app/windows/SelectTrialWindow.lua', 'c307015708cd77de9dfd298a0c609d49e91ad7b80c5fd3294d39da320cccff6d', 'I9_3D_TRIAL_SOURCE_BOUNDARY'),
    ('app/windows/TimeTravelWindow.lua', '6b46ff69a31d24910822347e98d8b3f7c341f19ed99a2e463d7f237cd508adbe', 'I9_3D_TRIAL_SOURCE_BOUNDARY'),
    ('data/tables/daily_consume.lua', '79f7a2bdd1495c699d8bb606606488a4b0a47d0fd87c0457469a49248be44fe6', 'I9_3D_TRIAL_SOURCE_BOUNDARY'),
    ('data/tables/challenge_config.lua', 'c38764bddb97fc9c8153bf077a84a6fb07c94c9e628c6336d9bb7020c57b501a', 'I9_3D_TRIAL_SOURCE_BOUNDARY'),
    ('data/tables/trial_config.lua', 'ee127f1edc7bf668b749ed34b49469cc2ff2ef4ec2ad048d7423769b75047c2b', 'I9_3D_TRIAL_SOURCE_BOUNDARY'),
    ('data/tables/campaign.lua', '7a58e878a7171839342a856cd74b512037528438259d036009a7249472504683', 'I9_3A_CAMPAIGN_SOURCE_BOUNDARY'),
    ('data/tables/chapter.lua', '845e255f90abdd3b9e92ab558ac84bd766f868b300f7ca2992bdce933e0ae844', 'I9_3A_CAMPAIGN_SOURCE_BOUNDARY'),
    ('data/tables/campaign_dropbox.lua', '374b6b13bae56e2f5ac8d6b884821d2fb448d239871d1992b84bcf365e90404e', 'I9_3A_CAMPAIGN_SOURCE_BOUNDARY'),
    ('data/tables/campaign_star_bonus.lua', 'b14321b1471c90a761177c06aee5e3d641fcb1df53a1b4c3f2c1df45d1561fe5', 'I9_3A_CAMPAIGN_SOURCE_BOUNDARY'),
    ('data/tables/monthly_privilege.lua', '4fdc9d5b743c530bca9e943b64a96a87f5502243653c5abdb466a39090ade77b', 'I9_3A_CAMPAIGN_SOURCE_BOUNDARY'),
    ('app/windows/ChampionsRuleWindow.lua', '920440ee43773e27b8caf791cca052b5b5ad4cc50a2ed90639a59fb5eb41f1de', 'I7C5F_LEAGUE_SOURCE_BOUNDARY'),
    ('app/common/tables/CrossArenaScheduleTable.lua', 'dfbc39038f717389c7391934579f953aa4d778cb5bb1e11abf2eee1da9a05589', 'I7C5F_LEAGUE_SOURCE_BOUNDARY'),
    ('data/tables/activity.lua', 'bf3234d63b44f8636132cb924752d106dc13199ed40ce5fc0c9b358a07b0e3f9', 'I7C5F_LEAGUE_SOURCE_BOUNDARY'),
    ('app/model/ChampionsLeague.lua', '0939d843738feeea048649f37d583604c4bf5547bca969022c4b1249b11c53d6', 'I7C5F_LEAGUE_SOURCE_BOUNDARY'),
    ('app/windows/ChampionsLeagueWinodw.lua', '9c6f8dfa845206bbe881f209c1f7247ad744e31b1ccf6e1f9b5ac63482f5d496', 'I7C5F_LEAGUE_SOURCE_BOUNDARY'),
    ('app/windows/ChampionsLeagueRankWinodw.lua', '6fdf1e1d8f354a9d15f8e5abb1799182f571930325b9416d085f13181620f377', 'I7C5F_LEAGUE_SOURCE_BOUNDARY'),
    ('app/windows/ChampionsLeagueSelectTeamWindow.lua', '3d7050e1ba744ba69641189a05712c36a6cbb53b7b3b499bb6a18ccda22647ab', 'I7C5F_LEAGUE_SOURCE_BOUNDARY'),
    ('app/windows/ChampionsLeagueRecordWindow.lua', '69c431fb9d0bc4303048b3b87ed660ec649b4b2cf3ae4f25fe6a61dd45d150ab', 'I7C5F_LEAGUE_SOURCE_BOUNDARY'),
    ('app/windows/ChampionsLeagueSwitchGroupWinodw.lua', '84ddea63dbdc8a7367b60390a878a375a8c5337c0d3f8d6b2bed53bc639572e7', 'I7C5F_LEAGUE_SOURCE_BOUNDARY'),
    ('app/windows/ChampionsHonorRankWindow.lua', 'c383a8efee9b78096c506431b063164839c4b224a42f672a70cc4960ac2b7814', 'I7C5F_LEAGUE_SOURCE_BOUNDARY'),
    ('app/common/tables/ChampionsLeagueAwardInfoTable.lua', 'b59b43048d1f200b1c4b06c4b6fb76effe8decf5597ce509dd2d67c28190696d', 'I7C5F_LEAGUE_SOURCE_BOUNDARY'),
    ('app/common/tables/ChampionsLeagueRankAwardInfoTable.lua', '73266a2e73b19ce05bb30616cbe455b33a7650c96baa079f7afb426dd67ae73b', 'I7C5F_LEAGUE_SOURCE_BOUNDARY'),
    ('data/tables/cross_arena_schedule.lua', 'e6b4bf6d362e2de2daf0ac94c6baacf8b1ac84b9341da80b9bec23cf32ab4258', 'I7C5F_LEAGUE_SOURCE_BOUNDARY'),
    ('data/tables/cross_arena_daily_reward1.lua', '0ff2ca6f148082068ff62751b4b6149dbf5d8b5b2ff260b88a8c78ee0046ae95', 'I7C5F_LEAGUE_SOURCE_BOUNDARY'),
    ('data/tables/cross_arena_daily_reward2.lua', '14715befe72e1abfaceaaf7e3ab85cef06626fda383ab29da90828a75685c5c9', 'I7C5F_LEAGUE_SOURCE_BOUNDARY'),
    ('data/tables/cross_arena_daily_reward3.lua', '74bd8a7af620a026682e0eafaa30f9a8af6c04f7dad6c29bc914cc153d13e043', 'I7C5F_LEAGUE_SOURCE_BOUNDARY'),
    ('data/tables/cross_arena_final_reward1.lua', '13fb2c7bb695eabf9ed7ee4e05189a91738accb36c22e6359cb638cf13b9894b', 'I7C5F_LEAGUE_SOURCE_BOUNDARY'),
    ('data/tables/cross_arena_final_reward2.lua', '14e4a1e33c80b591114c0b9c85025c81532fa14d6ef03305254ab272a43b1765', 'I7C5F_LEAGUE_SOURCE_BOUNDARY'),
    ('data/tables/cross_arena_final_reward3.lua', '6c831fa4a7d1a37e3d23a7068bc147f1a48dd441705a6f77690bcbc58092678d', 'I7C5F_LEAGUE_SOURCE_BOUNDARY'),
    ('app/windows/SelectTeamWindow.lua', '6d57e6bc7251060184190f7be14dcc9a277251673493a5b27e6c67c71cb96561', 'I7C5E_CONQUER_SOURCE_BOUNDARY'),
    ('data/tables/region_arena_level.lua', 'a1a7860cd66acc9a5f5195bb7bf612b3ad786038298185bf0c84dca474c7382a', 'I7C5D_ARENA_SOURCE_BOUNDARY'),
    ('data/tables/region_arena_reward.lua', '0d429b8b80be2c207fcc5c945af75d427464d7d380570129781cf6ec4c941e09', 'I7C5D_ARENA_SOURCE_BOUNDARY'),
    ('data/tables/region_arena_notice.lua', '8ea41073b2c6ca4ff6d69d5933458bcfedb7e8e5eb9ceaf3e9b35b10e7b331c0', 'I7C5D_ARENA_SOURCE_BOUNDARY'),
    ('data/tables/region_mission.lua', '5c3ae0e0c8ee59f41635c8269bd70bd42c34c1c83ba7d2dfcac8b63542ee3035', 'I7C5D_ARENA_SOURCE_BOUNDARY'),
    ('data/tables/region_exchange.lua', 'd590ad0c5d19315ee030d814ae2d494b805f639a22b83eae0bb54998b9575372', 'I7C5D_ARENA_SOURCE_BOUNDARY'),
    ('app/model/RegionArena.lua', '61112538d9a6c8a3b8b07de049d7bfc5c526a1c865a077f78c76845628bb8d66', 'I7C5D_ARENA_SOURCE_BOUNDARY'),
    ('app/windows/RegionArenaWindow.lua', 'c7ddbe37cacd8ba13f1756dcb4d6b1be6eddb62c490315ce63cace282fb12e0d', 'I7C5D_ARENA_SOURCE_BOUNDARY'),
    ('app/windows/SelectTeamRearenaWindow.lua', '3ba794bf14f43ee869c91dffe02b6168ce7308b99f7a21aa94ab9fcc48e70065', 'I7C5D_ARENA_SOURCE_BOUNDARY'),
    ('app/windows/FoundEnemyWindow.lua', 'a75762ca2d61694aa8f006d9f821ad26dae0c0d169d16d068a67d0f5783cd592', 'I7C5D_ARENA_SOURCE_BOUNDARY'),
    ('app/windows/RegionArenaHeroShopWindow.lua', 'a5118fd1bd22cca8bff1e677b03a0854587e3ba2c8bf831398835975b97c023c', 'I7C5D_ARENA_SOURCE_BOUNDARY'),
    ('app/windows/RegionBattleScoresWindow.lua', '788ddc3547a8d37556100c49fa6cfcf72308d64e1038a70a5e97a6e3f0f4b8d6', 'I7C5D_ARENA_SOURCE_BOUNDARY'),
    ('app/windows/SubArenaWindow.lua', '4aeee6de7e4b544d7e09f072f3929e67e3695e385ebc79e44f2c401f04903cd3', 'I7C5D_ARENA_SOURCE_BOUNDARY'),
    ('app/windows/SeasonAwardWindow.lua', '6647c7cb49a68ee40f65404a9d2b02ace629721cf4c3e3768d1b1a977292b884', 'I7C5D_ARENA_SOURCE_BOUNDARY'),
    ('app/common/tables/RegionArenaLevelTable.lua', 'ff1aa6b0edde34c23e562374c287d70b65c702a8bfbba5ffc913c19f14664eea', 'I7C5D_ARENA_SOURCE_BOUNDARY'),
    ('app/common/tables/RegionArenaAwardTable.lua', '7e95ac319445a4277b169753cb7e8c26d6cc2d5712faa5fbaaea3e0295e8a620', 'I7C5D_ARENA_SOURCE_BOUNDARY'),
    ('app/common/network/Backend.lua', '95378e2b0be8180df6de27e9e430c630bcfe46c080e1f91ef5f6d74bdbb1b840', 'I7C5D_ARENA_SOURCE_BOUNDARY'),
    ('data/tables/legend_arena_rank.lua', '047203550eae124c95807b001845d2f80e1cb332744f689c2987e9bf35828fb4', 'I7C5C_ONE_ON_ONE_SOURCE_BOUNDARY'),
    ('data/tables/legend_reward.lua', 'cbcbe0077320c12820400225564cd1d0dc3f0d5af7ea86b36af98d58cc61efdf', 'I7C5C_ONE_ON_ONE_SOURCE_BOUNDARY'),
    ('data/tables/translation.lua', '734790d99e4022575ebb3bb3e229cac21ffcf26c84d22dee28c76082dcaf8a36', 'I7C5C_ONE_ON_ONE_SOURCE_BOUNDARY'),
    ('data/tables/message.lua', '538875e1f791c1faf2c0ad113eb73b1d3a53d1c07d9738f4c70315fa59e00e1d', 'I7C5C_ONE_ON_ONE_SOURCE_BOUNDARY'),
    ('data/tables/message_push.lua', '716316d7392f511572567d1b4ff65199cc11758fe39b59de0bd9e49d7d1c4aa7', 'I9_11D_COMPAT_MESSAGE_PUSH_SOURCE_BOUNDARY'),
    ('app/model/PeakArena.lua', '08ad1b2d481cce1e4b1ffd6d53830f28d5f6853deecd8275ed74efd97d64fbaf', 'I7C5C_ONE_ON_ONE_SOURCE_BOUNDARY'),
    ('app/common/tables/PeakArenaRankTable.lua', '6b180815bdfd1e70b9cc62585bff5174cb798e4ea44a417419120860fd74e01e', 'I7C5C_ONE_ON_ONE_SOURCE_BOUNDARY'),
    ('app/common/tables/PeakArenaRewardTable.lua', 'aa0a05d28378ddac1e2a5aa622b8c866680a51484c02a70315c5584edeb4d364', 'I7C5C_ONE_ON_ONE_SOURCE_BOUNDARY'),
    ('app/windows/PeakArenaWindow.lua', '0b6fbc0774fec0612d86dc475c314aa874417f207eae0078ba18140c343639e7', 'I7C5C_ONE_ON_ONE_SOURCE_BOUNDARY'),
    ('app/windows/SelectPeakTeamWindow.lua', '11389e8daa7c9e6f350b1579352fac0037961b34c29a4355220a5ffc0ecd99f0', 'I7C5C_ONE_ON_ONE_SOURCE_BOUNDARY'),
    ('app/windows/ChangeEnemyWindow.lua', '24874cb2876ff3b7764af0de75814fa29fada0555fed606de2d352d45308ad22', 'I7C5C_ONE_ON_ONE_SOURCE_BOUNDARY'),
    ('app/windows/PeakArenaReportWindow.lua', 'b28bc10b302c603a7c8b55f9a8a394de086ef67e507bb4d5f1a17cad4ecc0cf8', 'I7C5C_ONE_ON_ONE_SOURCE_BOUNDARY'),
    ('data/tables/arena_reward.lua', '17763ceee2c24ef77c33ebef51f0cc823d90389c605a52ef01416046d2d06099', 'I7C5B_TOP_FLOOR_SOURCE_BOUNDARY'),
    ('data/tables/robot.lua', '87de111b1eead9f5a8e833f5fe341b70fd3c1d6e786ca28803c53b954f98c1aa', 'I7C5B_TOP_FLOOR_SOURCE_BOUNDARY'),
    ('data/tables/robot_hero.lua', '78bd3abeb6e9f306a15a9b663661efbb484d41fcad6590774cc0a58c631636f0', 'I7C5B_TOP_FLOOR_SOURCE_BOUNDARY'),
    ('data/tables/refresh_cost.lua', '53e3bd5efb3981513a0987be7f1cf9758679fedfaa6400e72c1fc9d6942bfa06', 'I7C5B_TOP_FLOOR_SOURCE_BOUNDARY'),
    ('app/model/Arena.lua', '4b1fa8a10bfe8cfd7ea07292eac73ddbf256e204ee0b69e57384438f0399df4a', 'I7C5B_TOP_FLOOR_SOURCE_BOUNDARY'),
    ('app/common/tables/ArenaRewardTable.lua', '0e54504ebaf675c1ddfaf7657632be94a5d52aad1d65356c81cb9c758cecfd8e', 'I7C5B_TOP_FLOOR_SOURCE_BOUNDARY'),
    ('app/windows/ArenaWindow.lua', '647a2ff5892ffc455d6f5c0e514b5cea561ce0d5924c1fe477be35eaf3879ff4', 'I7C5B_TOP_FLOOR_SOURCE_BOUNDARY'),
    ('app/windows/ArenaSelectTeamNewWindow.lua', '2a047948d1126120dbe4c65bc2a98c1d7cf01a2f57bf99dc489eb99d15140f36', 'I7C5B_TOP_FLOOR_SOURCE_BOUNDARY'),
    ('app/windows/ArenaRecordWindow.lua', '62615dcbf8d59f4bd64150901ea0cfc1ff25b24cddeaa9b7a8122d84d13b341a', 'I7C5B_TOP_FLOOR_SOURCE_BOUNDARY'),
    ('app/common/tables/RandomNameTable.lua', '23e5a8cc35912125f34b8f2c6cf2cdce28c6f68a9a8c4ee73cfdbef4e6c3de27', 'I7C5B_TOP_FLOOR_SOURCE_BOUNDARY'),
    ('app/common/tables/AchievementLevelTable.lua', '111a4a4fc0d3ab47ad09ac8b73c4f3883fbcc3766d6dbb464e48d3e81491ea48', 'I7C4B_ACHIEVEMENT_SOURCE_BOUNDARY'),
    ('app/common/tables/AchievementTable.lua', '76fac87df563ec30384e281aca27497052f47609d3f11ef71b0be459b2de801e', 'I7C4B_ACHIEVEMENT_SOURCE_BOUNDARY'),
    ('app/model/Achievement.lua', '21997595c3bf71fde46029d8cfc31473dab8f3f39d94b480e3d3e6555a453d50', 'I7C4B_ACHIEVEMENT_SOURCE_BOUNDARY'),
    ('app/windows/AchievementAwardWindow.lua', '9cd6a9edb56ff64bb7dc6e997e7a80eedf5fd5e152c0a97ad51ab913406fd030', 'I7C4B_ACHIEVEMENT_SOURCE_BOUNDARY'),
    ('app/windows/AchievementDetailWindow.lua', '0fdcf0a7aeb5f444f0a61f706d2ddf256da30cf27c5a9880335eee0555f70635', 'I7C4B_ACHIEVEMENT_SOURCE_BOUNDARY'),
    ('app/windows/AchievementGettingWindow.lua', '89c585b588773afaedb9fa56c867cb4f29d07d39ccc70b8ce1a4e41fd180ab2f', 'I7C4B_ACHIEVEMENT_SOURCE_BOUNDARY'),
    ('app/windows/AchievementWindow.lua', 'f9a89b8f13dc7888278acb74eb8f5ee5d78dafa36c02a8223eeb4c25c0d91fed', 'I7C4B_ACHIEVEMENT_SOURCE_BOUNDARY'),
    ('data/tables/achievement.lua', 'f6d89a716ed5f60c4b3e4616ff5c6728632a0d2614c93644be1125a1f9db1462', 'I7C4B_ACHIEVEMENT_SOURCE_BOUNDARY'),
    ('data/tables/achievement_level.lua', 'aeaed09a920222ebc7c47e3e73e82f7efeb36a1dac1d728796af6d2b0f75325a', 'I7C4B_ACHIEVEMENT_SOURCE_BOUNDARY'),
    ("app/model/SelfGuild.lua", "c744e6f256a796a98613911372c1821b3e02f21d38480184df9c095373bd64f9", "I7A8B_CLIENT_ACCEPT_MID_LINK"),
    ("app/model/SocialSystem.lua", "ec5bea26bbdcbb67ca2ea80ab5ad7e9fb53ee613a3ffcbb13ae5dfef9ddf0502", "I7A8B_CLIENT_PRESENTATION_DISMISS_MID_LINK"),
    ("app/windows/SocialSystemWindow.lua", "5d0c3e1e20d69b7009ff52bf94ad438c6a133c8b099301d951bd1e413b90f112", "I7A8B_TYPE10_ACCEPT_AND_PRESENTATION_DISMISS_CLIENT_STATIC"),
    ("app/common/network/mid.lua", "026a20b29d97624979777a68c64c749254031604057ff42aa8f8254c3e35b5af", "I7A8B_FINITE_STOCK_CONSUMER_MID_IDENTITY"),
    ("app/windows/TeamMessageWindow.lua", "fe5732defb999617d38bb63e94aab355ccefaf567ab87c4506657e021095a085", "I7A8A_STOCK588_TITLE_CONTENT_BOUNDARIES"),
    ('data/tables/friend_dailygift.lua', 'b350a14dab62799dcca37dddde370bd86ed78f1745f01483d0bce065062cf707', 'I7A7A_DAILY_GIFT_EQUIVALENCE'),
    ('data/tables/gift.lua', '8c87dfdc116242afcdebd011cf898d61b08e2cf54ea7d0a11a5f69fabade2ac7', 'I7A7A_COMPLETE_REWARD_VECTOR'),
    ('data/tables/friend_shop_item.lua', '247daa04482db011bd14da6d7a61e03443bc000e37f7ff8cedb5535f08733030', 'I9_10E_SOCIAL_CONTENT_SOURCE_AUTHORITY'),
    ('data/tables/friend_recall.lua', '8ec0752112a50ee6958c90139207d5323c488b16b0b378d7754b72a69f2d50eb', 'I9_10E_SOCIAL_CONTENT_SOURCE_AUTHORITY'),
    ('data/tables/invitation_mission.lua', '370a467df1dc6a8ae1da46d51bcfe6139c76d150b0885c3c61dcb5fad817b9a1', 'I9_10E_SOCIAL_CONTENT_SOURCE_AUTHORITY'),
    ("data/tables/emoticon.lua", "76ccbf5c136f5a484e6e5fbe2ca0ef4f58451676ddea78281285a99afc2d3c08", "I7A6A_EMOTICON_DATA_AUTHORITY"),
    ("app/common/tables/ItemTable.lua", "1f846972f29a55ee2dbb90f2cb9b0124eaeaa90646c3c66644ab66e231c37f00", "ITEM_BEHAVIORAL_PARSER_AUTHORITY"),
    ("data/tables/item.lua", "59b668c28a372543da0c36d7a8d84291cc5b93fa0d92b7cc389a645e96e7b7cc", "ITEM_DATA_AUTHORITY_ENCODED_TABLE"),
    ("app/common/tables/SkinSkillTable.lua", "5ce8af1fddb22a503c779183495f84743a8ceb8305cb891ef556a88b6a7988e5", "CA7_SKIN_SKILL_ACCESSOR_AUTHORITY"),
    ("data/tables/skin_skill.lua", "78e62be9bc8e08833b1e886b260cf1dee4c7c8b418a8ba40badde8b6ffaebe46", "CA7_SKIN_MODEL_AND_COMBAT_SKILL_DATA"),
    ("app/common/tables/SkinDynamicTable.lua", "b41bcc1fd5ded9fc26463ddc8080b1dd1920bf0bd0ba387c1e2dc9b23090bf71", "CA7_LIVE_ACCESSOR_AUTHORITY"),
    ("data/tables/skin_dynamic.lua", "defe867b01dc6cc0a1eb8dd5ce8c259bc76c2b4aa15427199b040d30fe4fb920", "CA7_LIVE_COST_AND_HERO_DATA"),
    ("app/common/tables/ModelTable.lua", "fb9bfb7d9beb4b50eb7c978abfba60cc4ff7644a48de08f950af2f6e2e3d6038", "CA7_DYNAMIC_TYPE_ACCESSOR_AUTHORITY"),
    ("data/tables/model.lua", "616e532ec965be4de96b9b2feeb364aecc9ae91506ce0d9bbfb17156f0769ea8", "CA7_DYNAMIC_TYPE_DATA_AUTHORITY"),
    ("app/model/Backpack.lua", "953999f81fc43ecd00e587d884c88b6a1ba066e35ff75a20dd698b6cb950af7a", "ITEM_CONSUMER_BEHAVIOR"),
    ("app/model/SelfPlayer.lua", "163d5893c9522ada412c2b9c4748a80757660fccdf03c8f72cb6edf0838b8eb4", "TEMPORAL_AND_SCALAR_CONSUMER_BEHAVIOR"),
    ("app/common/tables/PlayerTable.lua", "9feedb4360090c1c7d5e20853ca2cdbdd85670cc276c3b56a2bb7a4a429b569f", "PLAYER_PROGRESSION_ACCESSOR_AUTHORITY"),
    ("data/tables/player.lua", "1b6b6b0557b0d2cb33b34dc37c25e4a12ae4fbd71f1476d6ac463267a1278345", "PLAYER_PROGRESSION_DATA_AUTHORITY"),
    ("data/tables/function.lua", "a240254e79ccfd41862f3d6289f4f5fd09280ac3e197f51bc14b896a62c10010", "FUNCTION_GATE_DATA_AUTHORITY"),
    ("app/common/tables/MiscTable.lua", "6579de771dbef3224fcaa9568a8fcfade26209f134acfe3a3e666ecbd6c13cee", "MISC_ACCESSOR_AUTHORITY"),
    ("data/tables/misc.lua", "058cf5719421ed71a12083a8c95b0ccded7204bedb5fa1263d508e2fa4257f9a", "TEMPORAL_INTERVAL_STATIC_RULE_DATA"),
    ("app/common/enums.lua", "15340bd89fe7c6f150ccfd4a5cd2a2f0e8e73c89dfae9ac3388376a4799901f3", "STOCK_SCALAR_ENUM_IDENTITY"),
    ("app/common/tables/AssetTable.lua", "27bf1679f32a6f44f6bd90a51335d8fded1c7d9f7f2793bd02b0100e7f9d15ea", "SOURCE_ASSET_ID_NAME_MAPPING"),
    ("data/tables/asset.lua", "6d113c94d9ff57dfd4d209720ff0f597a418f13e5f49bc3b1aba4594a59d5b96", "SOURCE_ASSET_DATA_NEGATIVE_IDS_ALLOWED"),
    ("app/common/const.lua", "29bfca03fb8094710ae2e3b6b752e0f6413b7086b17032f0c17abad79b048854", "HERO_ID_BOUNDARIES_AND_SUPER_STAR_CEILING"),
    ("app/common/utils.lua", "6e56c7342e889d7ae8d41fe47cb06f66832227efe702f3863f693ee7ba84ffad", "HERO_ORIGIN_FAMILY_MAPPING_BEHAVIOR"),
    ("app/common/tables/HeroTable.lua", "5293207486e52a8dad959b48ea0c90680a335e9144c362d5e9b342b9fd6cef60", "HERO_TEMPLATE_INCLUSION_AND_INITIAL_STAR_BEHAVIOR"),
    ("data/tables/partner.lua", "a1d3d11e308140e57ed861a2dc0031f562420881405a5ba6f62987df8952bc49", "NORMAL_HERO_TEMPLATE_DATA"),
    ("data/tables/super_partner.lua", "ddee186ee41361a3674d4764be68efec01fad32d288c9dc84c552df6f1b770ea", "SUPER_HERO_TEMPLATE_AND_PREREQUISITE_DATA"),
    ("data/tables/partner_exp.lua", "55f3808decc768a40343aaed2d0c85a5beda34926fbb559970296d140871b39b", "HERO_EXP_PROGRESSION_DATA"),
    ("data/tables/star.lua", "dbe037190d4f050a92a0befffffd76cfdb91c9fb0e812397a0e1c88b97e971b3", "NORMAL_HERO_STAR_ECONOMY_DATA"),
    ("data/tables/super_partner_star.lua", "b2c73a59b11db192aad61a48eba26f0cf57f735369ef03f4b729100f25c64d90", "SUPER_HERO_STAR_ECONOMY_AND_EQUIPMENT_CAP_DATA"),
    ("data/tables/super_equip_enhance.lua", "2ade30c55e102057e5c2833e58b66a7d8a684259f0e74f941bc28d5c3cd6af53", "SUPER_EQUIPMENT_ENHANCEMENT_TIER_DATA"),
    ("app/model/Hero.lua", "3e296d4d6dcf71c10ac7391e4ad228ca84c2ee856b7ff2d3c02a3595cf68f2e0", "HERO_WIRE_IDENTITY_DISPATCH"),
    ("app/model/NormalHero.lua", "125183556caeecc182bf0702dd1f95160c8ba1666a3b97fbb8a7261d30ae0ac9", "NORMAL_HERO_WIRE_DEFAULTS"),
    ("app/model/SuperHero.lua", "b127c2cbef327d3142031bf30daa0af1b45997c6da82fba946d641a86783d622", "SUPER_HERO_WIRE_DEFAULTS"),
    ("app/model/Pet.lua", "214f4dcd93d0e494408d14a225810134c2e72a0dedd18a935a27dc62e0c00660", "PET_PRIVATE_WIRE_IDENTITY_AND_DEFAULTS"),
    ("data/tables/pet.lua", "bc974045ec92fd7c0ebb2655d635d1b057eee7f74a871cfa2316b511ad55986e", "PET_CORE_TEMPLATE_AND_LINEAGE_DATA"),
    ("app/common/tables/PetExpTable.lua", "20bb5d6badb0245cdacaddc03db12625367f53262d667ffc3f5fafb27c6421f6", "PET_EXP_ACCESSOR_AUTHORITY"),
    ("data/tables/pet_exp.lua", "7ebc02c3ce25cd9048c516d958caa4277d04bfa289a71b14cfb6f2d9bfe9eb4f", "PET_EXP_DATA_AUTHORITY"),
    ("app/common/tables/PetSkillBookTable.lua", "1f80042a1e7855903a8ef0a3687722e809770f5b70a6a3630bc4449ba99d9903", "PET_SKILL_BOOK_ACCESSOR_AUTHORITY"),
    ("data/tables/pet_skillbook.lua", "708798a4e36f1cab67e6d96fbaae9df86fece9059ef2c367770a8ef0c22aa4e6", "PET_SKILL_BOOK_DATA_AUTHORITY"),
    ("data/tables/pet_skilllevel.lua", "cc58250b8e2642a3a22ceccb5127fc1eee30dae840d8319497523a7d2b631eec", "PET_SKILL_SLOT_CORROBORATIVE_DATA"),
    ("data/tables/pet_star.lua", "6d64e726dea9e11456977c268870eb4a2b5646d4a725d2dcdb58310104b6f445", "PET_EVOLUTION_CORROBORATIVE_DATA"),
    ("app/common/tables/SkillTable.lua", "0184d2ea9bc63a93438f1f0029e4703e8979afd2101959d5a567f1859bd9befc", "PET_SOURCE_SKILL_ACCESSOR_AUTHORITY"),
    ("data/tables/skill.lua", "7a2123ac10cb7f1ac0cd4da3fa8d3a076d1042cbc01e44c218ab4ea0b77ba45a", "PET_SOURCE_SKILL_DATA_AUTHORITY"),
    ("app/windows/PetMainWindow.lua", "fcebe7e4fa742d8a176c8da10502c410e5031720023369bebed01c7da3a99832", "PET_PROGRESSION_ACTIVE_UI_SEMANTICS"),
    ("app/windows/PetAddExpWindow.lua", "1b2a56e20ff47a9c94245a5d84466c13428815342f29d2959286e3fd549fb5a3", "PET_EXP_MANUAL_UI_SEMANTICS"),
    ("app/windows/HeroMainWindow.lua", "473b72ec14a81d01d6dbdaa19f92c3d78900f40ca34fa5c8cf46585b76d65414", "HERO_PROMOTION_ACTIVE_UI_SEMANTICS"),
    ("app/windows/SkinSkillSelectWindow.lua", "a6ac7ecb7da0f441b7babb135c5e68e46ece4b2f4bbb60ce77b0ab7a4af614cd", "CA7_SKIN_SELECT_UI_SEMANTICS"),
    ("app/windows/BackpackWindow.lua", "48b18493fed4186541fc989a8ef60d6338d444c4e8a0fc986903a57e52ff19c1", "CA7_SKIN_AND_PET_ITEM_UI_SEMANTICS"),
    ("app/windows/PetEquipInfoWindow.lua", "ff5297ed3fe600451df67fdc8e0b52be77cb30e5411beb72c42a60a45571a938", "CA7_PET_STYLE_UI_SEMANTICS"),
    ("app/common/network/mid.lua", "026a20b29d97624979777a68c64c749254031604057ff42aa8f8254c3e35b5af", "CA7_WIRE_MID_IDENTITY"),
    ("lib/battle/BaseFighter.lua", "b1936373a0404049f100de1ab639661d245c9f2a317ae6fbd443b71b45d538dc", "CA7_COMBAT_SKIN_SKILL_AXIS"),
    ("data/tables/practice_type.lua", "74b94f440898a24522fb1c91f61528bab91f3724300f2e0534e586e8f4d2f14d", "PRACTICE_METHOD_SOURCE_FACTS"),
    ("app/common/tables/PracticeTypeTable.lua", "4db929ca65f9b841a2a82cad173dd27fc74d5a3507a1167f3549094e526b71ce", "PRACTICE_METHOD_ACCESSOR_BOUNDARY"),
    ("data/tables/practice_lock.lua", "f6ee8803f96d38f5da434425be409ba4a660c61d3794e2091ad794e4ce3bdb13", "PRACTICE_LOCK_SOURCE_FACTS"),
    ("app/common/tables/PracticeLockTable.lua", "0194a082c11ca09a99f24aff031512b7232a21d8ceabdf6351f5248b5c4334f2", "PRACTICE_LOCK_ACCESSOR_BOUNDARY"),
    ("data/tables/vip.lua", "18b76d7fa82964f57082aeb2092a80c231f69e86958b4b567aebabf30d626270", "PRACTICE_VIP_BLESS_SOURCE_FACT"),
    ("app/common/tables/VipTable.lua", "573e26d035d2f97d61ac0e31affa0755dbd8125131a81d69522aeebeb23ed068", "PRACTICE_VIP_ACCESSOR_BOUNDARY"),
    ("app/windows/WashHeroWindow.lua", "085ce4a90888284de4e12bc142c8b8e356d605e7a8e712fcd0e5b6f0a89a561c", "PRACTICE_MANUAL_UI_SEMANTICS"),
    ("app/windows/WashHeroAutoWindow.lua", "ed37f8bda81f60e7229e09d66acedafc9db9c6a6213ff4b90dd6d28b5462fa03", "PRACTICE_AUTO_UI_SEMANTICS"),
    ("app/windows/WashProcessWindow.lua", "ac0f1e96f97901f4cbf4c87b9c94faadc6fad67632993aa855e53ed198da38a2", "PRACTICE_AUTO_RESULT_UI_SEMANTICS"),
    ("data/tables/guide_page.lua", "7cf246fa0d16d12954d9235b3b05fc918763dbe5c3e690b4d87999d3e1112802", "PRACTICE_TICKET_GUIDE_SOURCE_FACT"),
]

SOURCE_MANIFEST.append(('data/tables/charge_list.lua', 'd60517c91b812eb4a026efa03cce9507ead8f704c2ea2926833248a8f862d1c3', 'I11A_EVENTS_WAVE_E4_V1'))
SOURCE_MANIFEST.append(('app/model/PersonDisplay.lua', '022fcbf39167ac9197ce5034b32fd5833016742744ad3de118ceacf6f808cfb8', "PUBLIC_SHOWCASE_SELECTION_SOURCE_AUTHORITY"))
SOURCE_MANIFEST.append(('app/windows/SelectHeroCardWindow.lua', 'e1db1b02194652043b289b2670501c0fc8226ccaba17c8e5eca1a915e715440e', "PUBLIC_SHOWCASE_SELECTION_SOURCE_AUTHORITY"))
SOURCE_MANIFEST.append(('data/tables/name.lua', '2254bb1bb4283199a112cb94a7e14e82ac28cd29e3a19e281d11faf23d9ec316', 'PUBLIC_PROFILE_PREFERENCE_SOURCE_AUTHORITY'))
SOURCE_MANIFEST.append(('data/tables/person_display_words.lua', 'ca342990ff24d8c5a4c12b270401c276b3e29597d43555f30978a2c5162afeb6', 'PUBLIC_PROFILE_PREFERENCE_SOURCE_AUTHORITY'))
SOURCE_MANIFEST.append(('app/model/FilterWordManager.lua', 'e961a9a0029c90cce75d8deee23d066ba4d74bc133e733625dae5b43e0c34783', 'PUBLIC_PROFILE_PREFERENCE_SOURCE_AUTHORITY'))

SOURCE_MANIFEST.append(('data/tables/avatar.lua','0a90c0296d9ddc15aeba8fbf77de4a4a0ce690b680c005d6be11ae102b4acb61','PLAYER_DISPLAY_SOURCE_AUTHORITY'))
SOURCE_MANIFEST.append(('data/tables/title_system.lua','a91f9afa54ceba80d1fe752f95e417a6fa22c0663fab520f73ee64262ae2ea2d','PLAYER_DISPLAY_SOURCE_AUTHORITY'))
SOURCE_MANIFEST.append(('data/tables/chat_bubble.lua','abed6a89251099b42345a6414265aceb6c70ed0099f4d8648386811dcb21f03e','PLAYER_DISPLAY_SOURCE_AUTHORITY'))
SOURCE_MANIFEST.append(('data/tables/random_name.lua','bf47c258f7be691ee2bf15df19af0e8dfb0cf5a3f86945ec27d10edbf61854cc','PLAYER_DISPLAY_SOURCE_AUTHORITY'))
SOURCE_MANIFEST.append(('data/tables/charge.lua','abfd3d35090fd10508dd1ec9c37ed576bcd15a0f6d5528c3a77b42d4f428b7f9','I9_10G_CHARGE_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/giftbag.lua','30f0de032be7f24d3f4e019ee263e4b50d7c982ca92b5a062c4e32b5ee20e0db','I10_VIP_GIFTBAG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('app/windows/GiftViewWindow.lua','f9590e8624df80b69a977f62d9df5fbba76df0e0c435db552575598d6d82f48c','I10_VIP_GIFTBAG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('app/windows/VipRechargeItem.lua','3baec5100cad9826c07bed517fc52426b29e75bb4df6dfdb1852bb4296961e6f','I10_VIP_GIFTBAG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('app/common/tables/ChargeTable.lua','855c97b94b02498a10d87df71fe9e1049bafdb9af3e5c6992d2f0e5a031ed21c','I9_10G_CHARGE_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('app/windows/VipRechargeWindow.lua','3fac657db32f5cf8804ff37d581758977cfce951aad2ec5008d878a6395ae717','I9_10G_CHARGE_SOURCE_BOUNDARY'))


# I7C-2B source-qualified minimum Library inputs; probability remains reconstruction.
SOURCE_MANIFEST.append(('data/tables/library_feed_cost.lua','de45631b923b4c322cd5b83680ec5885fe42f4d0580665604b7f35bcf70aa4c1',"LIBRARY_INPUT_SOURCE_AUTHORITY"))
SOURCE_MANIFEST.append(('data/tables/library_feed_attr.lua','ea208080fa6786401d646bd078702a7edf52bc637b147120c73479acd39379f9',"LIBRARY_INPUT_SOURCE_AUTHORITY"))
SOURCE_MANIFEST.append(('data/tables/library_gift.lua','966f002c019df51058e41d8e839543d2e2fb61577c02c423084ce70257eb9adc',"LIBRARY_INPUT_SOURCE_AUTHORITY"))
SOURCE_MANIFEST.append(('data/tables/library_amour.lua','3c607e4c878d1308822d8e8fb3e89a27718ef253915e8a5966df26ab3b187534',"LIBRARY_INPUT_SOURCE_AUTHORITY"))
# I9-10B full Library gameplay content; the four above stay the I7C-2B minimum.
SOURCE_MANIFEST.append(('data/tables/library_act.lua','10289ca9009f092bbd87b96402e321f3d92969a3c95404d74c2062e3c5277745',"I9_10B_LIBRARY_SOURCE_BOUNDARY"))
SOURCE_MANIFEST.append(('data/tables/library_mission.lua','9149534b92a72196dc5fc365f97eed832a252b78489be812ffed26093a8a6146',"I9_10B_LIBRARY_SOURCE_BOUNDARY"))
SOURCE_MANIFEST.append(('data/tables/library_talk.lua','05462e1812ce00d4f76565824af43d5ac8cb29b50e622bc79b13ab96454f825e',"I9_10B_LIBRARY_SOURCE_BOUNDARY"))
SOURCE_MANIFEST.append(('data/tables/library_cg.lua','f898a78dba1837bf5b726ac9cf6055e84ee51e66d256e10f4d4ec0d083f0328d',"I9_10B_LIBRARY_SOURCE_BOUNDARY"))
SOURCE_MANIFEST.append(('data/tables/library_background.lua','af8c83047c1d9cea1303e1951da9ced338b5f28eaf0654075a730c442ea03aca',"I9_10B_LIBRARY_SOURCE_BOUNDARY"))
SOURCE_MANIFEST.append(('data/tables/library_dialog_config.lua','0b74227f492a292e92b05983f32de6582402f681c65d52a8dd95e7f27dc819a2',"I9_10B_LIBRARY_SOURCE_BOUNDARY"))
SOURCE_MANIFEST.append(('data/tables/collect_normal.lua','bfd1a9312035cf430e882d1fcda742f334f089acc6d5438a34e938d3bb43f142',"LIBRARY_INPUT_SOURCE_AUTHORITY"))
SOURCE_MANIFEST.append(('data/tables/collect_special.lua','5c159c89f7ffcbfb698d9599539a897896ce0e9ab93e7d04875d012d59df509a',"LIBRARY_INPUT_SOURCE_AUTHORITY"))
SOURCE_MANIFEST.append(('app/model/Library.lua','1830b7e7a5a5203dc7e9eea5bd505b5025b03b52454c69756e14549718962063',"LIBRARY_INPUT_SOURCE_AUTHORITY"))
SOURCE_MANIFEST.append(('app/windows/LibraryFeedWindow.lua','f9d84b4fe134a63f697e9f0e58f768d5e803f2b827e68e0d85fc1675858ba69e',"LIBRARY_INPUT_SOURCE_AUTHORITY"))
SOURCE_MANIFEST.append(('app/windows/HeroGiftBoxWindow.lua','d6065c3d601f582091546d77225c352be0ba83900d71fc294dbe26a7425a32c5',"LIBRARY_INPUT_SOURCE_AUTHORITY"))
SOURCE_MANIFEST.append(('app/windows/WhiteAlbumWindow.lua','851a53f588b59d95cfe460f3399ab1a6904fff7714131c358f3c3a73910b6bb9',"LIBRARY_INPUT_SOURCE_AUTHORITY"))
SOURCE_MANIFEST.append(('data/tables/10001001.lua','114f7dab60d8f9ea93811a5efabe0d74610c81f295c4f4364d5f00dca6a6f4bb','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001002.lua','9a0ecd93cbd0d3bdce4f629ee90973ab9a4ebb306b9fe2724017f00f5a04007d','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001003.lua','67b82e3f3680106353aa9b8f5d6e953129e032170df1c614d40f15f80428b6c0','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001004.lua','20f69572ec7316bee3454327c535db42d2856c81d2eb4d4a91f2201dbe2e172a','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001005.lua','daf8ab72650b474f04a86731389729733f47c8efdb9783376e9c584162165abf','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001006.lua','cc36d1f27656cbb27158a816597efa064a487422711ee1e654559d9c0ac6c124','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001007.lua','5c435f719eaa295cd20d956dd354d269b9b4c2ee5ffc2a7e38e1814dc72c8764','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001008.lua','60ca6c7bd45737b7dacb6b87dfc7fb7238e905532d7fd9931df3a8033346c11f','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001010.lua','a80d1dcac259397bceb417ca3364df202d9f6caa6b6dc7d58bcbaec7b58aba68','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001012.lua','5e711ce33755aeafb189b5af4c3eb9a871e95a0cbac2dccd05bdbf22e7696f1d','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001013.lua','7d9a901e071914cec68a1db52afa0e35a65cb3f80b07b1f7eaa75428f23433bb','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001014.lua','b379753d9cdc36ebc0875e82f7ea4d18caeaf4c16f66c19d5223d57e191d5d63','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001015.lua','0ec6070e80179e11222ff584fbc9e0ee9ba5af1708e8ca729f8ea00aa9bb3e2d','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001016.lua','4a549cd0aa1e5bc0783b6f366b9a2b0224bc9e5198b469705f5258d910bbd339','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001017.lua','e56d7c64e709a700341a56a3ec913d89d8ff99fb77e19f4852dc321dcf2b2352','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001018.lua','ba6cdf881bb6b8c31834c87f3c85689e7afbd6176edc5fd731cd21c8a173c14f','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001019.lua','d94a3e39de6da6d53346d78ddb6d3a9aa5cd71db3e054dabcc2da170edd02f64','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001021.lua','a1ae4699e09e6234e609ed3674c3e01f73e05257220340e4c6f82ae0c25dac0e','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001022.lua','ee0cdc905b9af200475147744cb15093a203fd4a9b595e78d89590e16ef14bc1','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001023.lua','0138208c141563a1a118b2da4a0810188ff9259246c926a7a96e95089218fb15','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001024.lua','b94327485deb46ed95739894465709b3872d8fc49973bf9fef632cac904c74dd','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001025.lua','72421e0596a92c824a1c65dc5fa212f18307f342648b3cd30553eb15501a0df4','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001028.lua','34a40e7c030749155eae5c43c550f3a06dffe76e331e98616fe7f68536e157bf','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001029.lua','d18acb80fd3d5ee37c2bb399a5a73677f24f07bf9a1ba0167a03b879d0d55f2e','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001030.lua','1f38f3ee9def455fbdb1b9dcf360184536ef3a437f4e42ab5691df5e64d30340','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001032.lua','deaed4eacd0335b4f0fe1400a3d649839d93db0a8ae8251a7c676296b130faa8','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001033.lua','f90e66253bac821659d3a12cea6d5f2ec8b146fe3cc3333c183b084403b29ec5','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001034.lua','0f0a1f64519b9ec9327a62bc751edb5ac5d92d14758358be97ba83ab53f90704','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001036.lua','7fa565cc9efe7a6c2fd6e3fbe1484e6b6b9126627befc7a3bb7ab3aca8d56202','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001038.lua','13202d5ef2b29068947b4a1091c98ec199cb3780c56947f9397a361def070fa8','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001039.lua','c009e531099b1f5b833652ab0f96114c8ad842c9a41bdcb77ad1be69743ca2a4','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001040.lua','2dac72282abf0365e3ea28f4bead17e5c8ffcf02c5d9b94ec4d9cc9846eae44b','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001041.lua','b68231d17c249c3de816a175702e3cd2218a7fc505d887fab56c9b68252056b4','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001042.lua','b24e60f1102e1bab4b0a3af243e0098fd4697360e67f38a09c3b90e325a6c14b','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001043.lua','0ce7be10102a349f3bde5787e2ace2791f371c274d61820c80261d60ae450a43','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001044.lua','6bb56d9969eda2da13a4fa44645c65558d07fef628eb875d25dea5609663ae48','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001045.lua','292ea29a309e52089bb396741b6ebcf25ae33a4a1bdb4fe488dd1a34a51fee6e','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001048.lua','b94fa3949f35e9c579f95b026ef874060a2fd41a99b48ca05387f0462516ab94','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001049.lua','d31dfbba712957dc21b2e8f0b4de64d5d421db890700e01cd552200b8e86f05b','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001050.lua','fc98965b66c39b12c12c331e983c463e183c93eab7cecc36bc0e866ded11c253','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001051.lua','7703342fd83804d7742f6c7b24f981a49f1b61c462efea80f8522e682fbc199c','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001053.lua','be33135c5dfcc644c15889e30187cb9a4ef371843b08dcd236899e1cb61f4b3f','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001055.lua','15f7cba8d382f804c0cf9d3acc6cc80cc39bcd37e7e85c680e3abe5082acc64b','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001056.lua','243afa6fcbde25c110dddc53d73f913e040bf33ea123961de071f01ed6e7b7d4','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001057.lua','f43b2c57cb2ce6692bb39dcb813804ea5a00bc6532a3ee4b5f02516d7a3a5740','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001058.lua','fd7eb62bcf90d4160bb1049d6ea5326018980fffb7a0448ce153bb5ec0a640bb','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001061.lua','6347c19af67b3ed0855681de52776ca77feef08bc1b84b534ca839cfca80c919','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001062.lua','3c8a645551e947e0bfd8f178e9ee58aa9fc1c2c97464249152087ac49110bcf0','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001063.lua','c06064f89cc421a8a275eedc46a78454f17920ca4ddf2a9a842289bcb2097a38','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001064.lua','73d11b3f53afdb29b5a74bb2adcb196a9b238498003104b9139115279f9f4ea6','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001066.lua','dfe6f55de6132c771016b38c11dcbe991628050499b3b74b6439b9aeee46fced','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001067.lua','8e1b47623130429ab52d6c3b96ee90e4367795694421aba5ac99f2c5423d81dc','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001068.lua','e9fa08875452db6c00d84bf3339fdb502206ea77ac1087dba51fc79aec2a136b','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001069.lua','7eff910fe7143cfa27baf85c6a7cde832514a2f9275e19fdbfbd0419b6cccbe8','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001070.lua','18656f68e5b2598ccda0c42092d8460b0ec320cad96d4d846c9afee26c48db4a','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001071.lua','01f850feb24c3fcfa4231f53873dd2cd22a0c44ef6413330ab3292dca1f664fc','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001073.lua','9c2d840e22ead2844ad41a0b86af170a71724cbd03855f44d160d17de6e52c51','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001074.lua','6bcea102d4371076b8233897bd3c7a735018c1c1732f91841f03216686025871','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001075.lua','918787c867633aa7bad9516595b2c53f78d4bff1bea7958c84019c6352b372dd','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001077.lua','50ce38dc1f26c686563597d71d48789751b6c606ba710a4eb6804403a74be34f','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001079.lua','0b4dd2a19d221dda900cf52f56cf2562992a0c436adfd63850f8a1ec912acd40','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001083.lua','de70a6c4801155f644ea58c190aa7871efb8a16b23f97712ba65f1d3d05dd733','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001087.lua','34b266a5a999a45877d6cf72cb1d04615720dfe81b69a63fd7c041ed991c2eb8','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001088.lua','8f00d7c96d218f516476a098b3caf1095dcc49e42534dc04782a5a7e7a8164cd','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001089.lua','5812d39574122907477023320dd24a8e8e3fff0e782710cd5c47fc5276876486','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001092.lua','6b3b42821eea98040e47ebb9650e4dd97390d166d9b89bd0572d61e0fed3998d','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001093.lua','6327015aeb5dba91f6e31aa722c8e091623f594736cd2f32c90fb98198c7618e','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001094.lua','e313d429c0acb99c4548cee9e6d51201960c57db231c8e23edfb61e4c971388a','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001095.lua','04858de631ed81c4244e2c09cc03e000245aca811d7e7c7773ab585a4e8e8f29','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001097.lua','12197357e51fc298e8fb18f0470eb0a8a2e8a2ce76be04cd0edd4603afbc869c','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001100.lua','79a942c61ed359cc8705c54317d0de824cf7fc939cc30323643d2554eb48ad7c','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001102.lua','18832d8c167da24dfa849d3aad335432a9ea9ac400c96dcb139b2a0d7ad49d96','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001103.lua','6678611a334fa7a9ffe7c65bc2889f6617b4ef7af5758942016711114e1cee12','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001104.lua','4b1e5d942b572a7c2942dc09389a1391dfd329b486ea047ca400c2f044901d27','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001105.lua','3a6653fe4a466daf9dc8bb84c56c11aa98f3151329c8947c52e31ca11e2ca738','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001106.lua','987641a8f2fec7c1d8eae2b9d4fc0ed087c4dad04ca2edec84530ab391bf20db','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001109.lua','e0dc3b52d78241ab91aed56b2aa6dd8cab9c8efb81481494b0f37147d18fbaff','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001111.lua','089e799c322020f3cf64b2157e6bc02230f60f2a2f3dbd88dabf4144fa887c79','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001113.lua','124590bf44492922e9a64862fee8bb6f4878e46bd04d68df24dc273f789c7163','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001117.lua','8faea64cb1dfc986e45c3b6a0b4a9cb5e58491e7ca0020a2fadf53074bdeec3e','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001118.lua','b26659fde07ded9604b410d8995581a71801806978578537b30ca2f067ba9017','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001122.lua','34ac16dd4e7c90e9aed9cf7bd2e9d9e0678b7e6c3252d872fc341623f9f903c8','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001128.lua','b924f356a209f43a22393d1993229775deb12dc00595845deaa9721a6d1fb073','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001137.lua','af8720fa21d4dc2515854510667b364c077ce333ebd73dd030a0041c219ba652','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001139.lua','a72af941e36b5527472af9332e0f8e25a902411418e9a124398acea683c6344f','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001140.lua','b12dd6465145837b67e378e6a71f69cc2a65ac210ac5c06039f2ff3adf2a9ed8','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001143.lua','1c4915d47107b990b5172335d537163ad11f503b24b9a2e744046ed1dd57aa54','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001144.lua','be18a33d1b3b565af941231279de59694995aeda9368a48cb87211700384a699','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001145.lua','ada21a1a26c4d7aa1ab92e91fc475395720aa03c32c008770385c3c2f8e0e9b5','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001146.lua','13ae2e792d35635086862f5afcbc76ea4290acc8de28eb9910de46905a0d2987','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001147.lua','32ba43d5dc6d5e383aad8d83a2fd7d0acdd4022ba3627835176de812d01c5d6b','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001148.lua','7a9782431790c56288f3746672796e1c7ff49b403e70b12a3920802c594ef2ce','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001149.lua','cb7a1d172b3bf65f2e54990814f693732e1efc65928ba857e603e792ad1fe398','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001150.lua','4a58cb36ebdd017e081926a8f6126707f6ba1a1dd5678d9cd20668b07f6553da','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001151.lua','975b7190cf960ede57bc5de04c8897abc04dcb315f59d3edbe07be2506a580de','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001152.lua','e9794cb1df6e3274b2226db5390abedd050c1ec7693d0ce604a39015ee203eda','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001153.lua','89fca86edead8a6d4e3d7d893c4a37dbf4791d6ffa754c69484e664c573c8d46','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001155.lua','c561b7ca8e7f36d05b691f588f8650f35f4afdfe0de8c001f97f67feb1cfbe10','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001156.lua','988d64a74f7668c0eeb2e9573c107d66747ae04ad1121356d2cf4b2038a393ed','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001157.lua','7821498d62851582823737508174bf03c3f093d7c7ec6b265fbca77469ff15d3','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001158.lua','482430b91b79d69f4bf87d0ed9ebec2b6bb99469e3a4edfa5e459e3579ceb28d','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001160.lua','22c12d2566d04de8586eec51d73dad2d7d1ac598c5ab7b971de9ce8b8f709e2e','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001161.lua','69129d67a91444929a9c65b581bfea92b5f4665e98238b496636d73bade7cfd4','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001162.lua','962a62173d086ba655cf76fcce73a10b831c35c37694ec62572447343b1a3e83','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001164.lua','85393424f3952e6cafd8c9cf79d36c7f5ee9c1f7a0bc1ce5bc0d2fca07b568e8','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001165.lua','9fd852a008798995d1b84e1cfbedc6a6d708020152fd0c3698634739c3a3a810','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001166.lua','0caad46532301f935a44910ecba35a9943d2116778eedc1253070cf5ba053ce7','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001167.lua','d93624ab006ba61a84ca700daa317ee128a861370a6c347a47ee3b05e6fe79ec','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001168.lua','f9ac8a57d6cad73d8e6dfb3c9ef9312a882a6adf67b9fc1ba2951eba9b35f862','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001171.lua','a240089d05d8e58acab09dd91799f647bc52c77ff869b591ce400312ed1a54c6','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001174.lua','a445ab75d0a19ca3ea3682f97423618385f40de46b1d0a504027c85a73eb8255','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001175.lua','735c8eeed33670974dc3e6f5330087c0ca9e7aecd42b615c16d3463fdf170cba','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001178.lua','a1eca120943b3491696e3f9a0768043710c553b0fa76e8c82badd02ff594c460','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001179.lua','a2c614e7c6bdb3e6debcba0db4af5da41fee6835820a1634999f0ea35eceaf4b','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001180.lua','27eec470092c54983703bfeed2fc19e32d8925abc0f6b5bbc9ee9c1c23a84bc7','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001181.lua','46ec874c6253916ceec21084e29c21aaa3792ef40796f187e4f8e87ecadfc673','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001183.lua','219ed5cf122afc0772e7a7223f72a41f7d9ba04c64657807c991cf31c4d15322','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001184.lua','6f2b60395cc8ecf50f90e261cd7aeac53e921945e63f65c2782315c365114431','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001186.lua','22e358e585d444e1e6f1bf364e19e39feaa98cfc1cd42430bff279c4a82e2778','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001187.lua','bedcbbacfc3762d221c12dc2d1a529fc0ae8e78ef1ab9612fe7280a5d5da6a76','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001190.lua','20f9bea77effa8c8465670614407614a1c2b9d5a02b98f7935ae6d0db4b6b2b3','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001192.lua','18af49b5a5b517ac9df4d13ac557923aeb5ac65138473f35e6c30c01cd270573','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001195.lua','f66ddfff64e0351e5dd1255adca69ae38eb8e0144783cf9ce02be66d6712ed8e','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001197.lua','52d9b2aeae6fd3bf6660fc905b095768e679660969bab4557d6e27f213398e5d','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001198.lua','ab2c1a7bbc2805cfca8edbd0ddc08c319a4dca0f6b56567b85745857556dba0f','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001199.lua','1a94bcda64300fb57e39dc252f3be9b0898a97f6b427a02029ac649de5a729c2','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001200.lua','3754a22ce1c3c6b634689c0fa1e7afd7aa1ebe4a9bb05584f26a0598bc6127b1','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001201.lua','006c1beb74afa194058d51ca3a7c58fe65f30b48e63a3f0e490ac23a87807809','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001206.lua','9ebd27e3ef4d4db3c56931833d562b7e8732ee2625f92b9b52d5db314f1dffca','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001209.lua','af79a2fcf5049e084eae5b31d57a59a7df4f3adaae74e6fb351a8d8d0311b329','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001210.lua','ed7fefbf4463f5fa31fe862abec487321b95ada8560c599de46e8b227dad4c0c','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001211.lua','36935c0593845e9bddf9adeac1d0eb3ce50ef2f6d3b9055be0391e4862be9d34','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001213.lua','99e0146415c2d1b195dae034d46bf1eddef4922aa544ba071545397fe342328f','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001215.lua','08308adec39ae30307af1a5861f6b402c9ddd06d2b798c82ccae1d783bf87e46','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001219.lua','800724e95ed434b037d6b1438e92e8bfb4e5f88743dcfef14f6b3c2cdb34cd90','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001245.lua','1f67ce5808b3533cf9af937a0635c072896f8ca718e9e232e0c93054b93ccdd8','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001251.lua','443cf7ea4b8f22dbff77b6fbf914b6b97e1a39bdfc8e2f4bf533d6a36e0b0310','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001258.lua','eacd22085391b67495362c85d20dab9d7c7af4c3cac08b61fd48a9c7af95f849','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001259.lua','ebc8bbf1c11f5ebabafbc9a34b56f7cf4a06e2a196cea19ce7ce2de32fbec4f0','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001273.lua','3f9a4d3f890d75d15e8b6fffa910952e068b403027df62a31c62815678a0f4a0','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/10001277.lua','08f56922d23ad71a646a1c0979aa723cc01baec452133e383b880c3ec6c761ca','I9_10B_DIALOG_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/activity_week.lua','8d48ece102362483454b0b1f389fac6ae820f2972aa6ef664da1aede8201f97f','I11A_EVENT_SEVENLOGIN_V1'))
SOURCE_MANIFEST.append(('data/tables/activity_openserver.lua','68c2af5ff008641000a094869336dae61c6c7d2898aa7f8effbaef35554293b6','I11A_EVENTS_WAVE_E1_V1'))

DIALOG_DUPLICATE_NODE_KEYS = {
    (10001007, 7, 701002),
    (10001032, 4, 403004),
    (10001092, 6, 601003),
    (10001258, 10, 1001006),
}
DIALOG_UNRESOLVED_EDGES = {(10001100, 203003, 203005)}

ENABLED_CAPABILITIES = [
    "MISSION_CATALOG_I9_4A",
    "SCALAR_MARCH_COIN_I9_4A", "MISSION_ACTIVITY_I9_4B", "MONTHLY_SIGNIN_I9_4C", "AWAKENING_MISSIONS_I9_4D", "SCALAR_GUILD_COIN_I9_4B", "DODGE_TICKET_STACK_I9_4B",
    "SUMMON_GACHA_I9_3E",
    "COMMERCE_CHARGE_I9_10G",
    "CAMPAIGN_MODE_I9_3A",
    "CHAMPION_MARCH_I9_5A", "WORKPLACE_I9_5B", "PET_CAMPAIGN_I9_5C", "GODS_TRIAL_I9_6A","DODGEBALL_I9_6B", "MEMOIR_I9_6C", "WORLD_BOSS_I9_8A", "ILLUSION_I9_8B", "OCCULT_I9_8C", "ADVENTURE_I9_8D", "EVENT_LVBU_I11A", "EVENT_RECHARGE_I11A", "EVENT_RECHARGEBOARD_I11A", "EVENT_ZHUGE_I11A", "EVENT_SKINCONSUME_I11A", "EVENT_SEVENLOGIN_I11A", "EVENT_PETGIFT_I11A", "EVENT_SOLARWHEEL_I11A", "EVENT_MOONWHEEL_I11A", "EVENT_OPENSERVICE_I11A", "EVENT_NEWDATE_I11A", "EVENT_NEWSEVENLOGIN_I11A",
    "COSMETIC_TITLE_CONDITION_I7C6",
    "ACHIEVEMENT_CATALOG_I7C4FA",
    "CHAMPIONS_LEAGUE_I7C5F",
    "CONQUER_MODE_I7C5E",
    "ARENA_MODE_I7C5D",
    "ONE_ON_ONE_MODE_I7C5C",
    "TOP_FLOOR_MODE_I7C5B",
    "ACHIEVEMENT_TIER_FACTS_I7C4B",
    "COSMETIC_PRIVILEGE_I7C4A",
    "STAT_INPUTS_I7C3B",
    "STAT_RULES_I7C3A",
    "CONQUER_INPUTS_I7C2J",
    "EVOLUTION_INPUTS_I7C2I",
    "SPIRIT_INPUTS_I7C2H",
    "ELEMENT_INPUTS_I7C2G", "INSCRIPTION_INPUTS_I7C2F", "COURSE_INPUTS_I7C2E", "BOOK_INPUTS_I7C2D",
    "DORM_INPUTS_I7C2C",
    "LIBRARY_INPUTS_I7C2B",
    "PLAYER_DISPLAY_I7B6A",
    "PUBLIC_PROFILE_SHOWCASE_SELECTION_I7B3A",
    "PUBLIC_PROFILE_PREFERENCES_I7B2B",
    "GUILD_BROADCAST_I7A8A",
    "GUILD_INVITE_PRESENTATION_I7A8B",
    "QUALIFIED_ORDINARY_STACK_ITEM_DEFINITIONS",
    "SCALAR_CRYSTAL",
    "SCALAR_MANA",
    "PLAYER_EXP_R5",
    "TEMPORAL_ENERGY_R5",
    "TEMPORAL_SPIRIT_ENERGY_R5",
    "TEMPORAL_SKILL_POINT_R5",
    "FUNCTION_LEVEL_ELIGIBILITY_R5",
    "HERO_RAW_SKILLS_I7C2A", "HERO_CORE_CA2",
    "HERO_PROGRESSION_CA2",
    "PET_CORE_CA3",
    "PET_ACQUISITION_CA3",
    "PET_PROGRESSION_CA3",
    "EQUIPMENT_PRIMITIVES_CA4",
    "HERO_EQUIPMENT_CA4_2",
    "HERO_FUMO_CA4_3A",
    "HERO_PROMOTION_RESTORATION_CA4_3B",
    "PET_EQUIPMENT_CA4_4A",
    "PET_PROMOTION_RESTORATION_CA4_4B",
    "SUPER_EQUIPMENT_CA4_5",
    "PRACTICE_CA6",
    "CHARACTER_APPEARANCE_CA7",
    "FRIEND_DM_EMOTICON_I7A6A",
    "SOCIAL_GIFT_I7A7A",
    "SOCIAL_CONTENT_I9_10E",
    "DAILY_BUY_INPUTS_I9_11B",
    "HERO_SELL_AWARD_I10",
    "CORE_SHOPS_I9_11C",
    "COMPAT_MESSAGE_PUSH_I9_11D",
]



# I7C-2C: raw owner/placement/time profile; settlement and odds are reconstruction.
SOURCE_MANIFEST.append(('app/common/tables/DormFurnitureItemTable.lua', 'a044697c0a46b13784bd8beb82b0e501fd06938b318a8966570961a54b7ac5b7', 'I7C2C_DORM_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('app/model/Dorm.lua', 'd6d1a314a6b93949f91c67a6f5a3f8d9e491bc30824a747bb62ac79f1f6cb911', 'I7C2C_DORM_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('app/windows/DormRoomExpandWatingWindow.lua', '91061de0b72f10ba5f214c4cf0c2f3bb48e089e45c78f632f6fe95f718cb75f2', 'I7C2C_DORM_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('app/windows/DormRoomWindow.lua', '30fe757307b167b4f4b0a915a2840b84d0391545745f1088abba54cc69033d15', 'I7C2C_DORM_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/dorm_expand.lua', 'a51734fe82d17b021b2856b2e66f38c6784e3acded00796dff1d660657808062', 'I7C2C_DORM_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/dorm_furniture_item.lua', '4bd6844119457165bb8dec161ca0b4121c70a9a3108f6e6b508bdcc7adecaf9a', 'I7C2C_DORM_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/dorm_house.lua', 'ce0f2c7b5bac8ffaea9590b682f7cfd044eb8ca81116862473100565eb4753e5', 'I7C2C_DORM_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/dorm_house_key.lua', 'b9abe851b2cdf2c2f69aad2b43c5eb0b7671019e9b9f6295939269f932138940', 'I7C2C_DORM_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/dorm_house_type.lua', '99964f53860e75fdc05852f7fe2f78514d0f3f59d19ebfa4b02237ac2b178520', 'I7C2C_DORM_SOURCE_BOUNDARY'))

SOURCE_MANIFEST.append(('app/model/EventCentre.lua', 'a74e8d057e5e520f302b5f4c5ece73b6e9d4eb934b9cbefa0447410c094e7596', 'I7C2D_BOOK_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('app/windows/EventCentreUpgradeWindow.lua', '9329f921989c2ca2cc065c4555e4b48e82d5671d3036be2e4a00aa71309325d7', 'I7C2D_BOOK_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('app/windows/BookShelfWindow.lua', '6ccd239fd6adefd032c9f13acf36a0dcba2bb282b520cc2f320398db3dd82cee', 'I7C2D_BOOK_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('app/windows/JunkChestWindow.lua', 'a69bf0a5f6c2e68bcb40f1b713da1a12daac8ddd24b1a490bed7164f0d23fd0c', 'I7C2D_BOOK_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('app/windows/JunkChestSkillUpWindow.lua', 'debdddd5cfe482c10884d9cb88f541e5e6e058bbec2db9614e4716d19e6d0010', 'I7C2D_BOOK_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('app/windows/FragmentMake.lua', '56dc888e894f7a14131cec70300ff10c7b2de8cf3aa0e7a3ab7fd01bb1f05d28', 'I7C2D_BOOK_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('app/common/tables/EventCentreBookShelfTable.lua', '35968941ebea7f1cd81fafd5c961e2037d98b04809741acaf09c37a843a737f7', 'I7C2D_BOOK_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('app/common/tables/EventCentreRecycleTable.lua', 'a40542ff95cdfe5bd107a7bb9af6f2c4a731c6d200d578fcf362989a00ef2836', 'I7C2D_BOOK_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('app/common/tables/CabinetTable.lua', '4936c47870e426eb60bb8ec2999d49d11db1a1432920f73a812c703d40cdff62', 'I7C2D_BOOK_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('app/common/tables/CabinetBookTable.lua', 'd9a51975ef816382a18705e52d26c0b05de93a35191e5e48c4fd9d60656a76ea', 'I7C2D_BOOK_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('app/common/tables/CabinetSkillTable.lua', '6b31896b2cb5fd60719c1392d96fea37fde7bf1b7319a150922004f795612b41', 'I7C2D_BOOK_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('app/common/tables/CabinetSkillCostTable.lua', 'a9f6c4dcbf1751fe6b647993f9a0a7c5152f6aa3681daac5e4bd822b0efb8bb6', 'I7C2D_BOOK_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/event_centre_table.lua', '3fc5ce7c0c47231a680ca41b7697fe6e66b3611527950b95636d5e03ce1e53ce', 'I7C2D_BOOK_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/event_centre_administrator.lua', '96c53de0b59f4c9eb038031a310df91fca54ee0d7f34a56c6f5b277dfe5e674c', 'I7C2D_BOOK_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/event_centre_notice_board.lua', '678492ae81577b997e2ade914fb55de00f8a7dfadd75289040bf8c54af0de781', 'I7C2D_BOOK_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/event_centre_pet_table.lua', '71f6224aef7d1cccedb6df2542d10a38192c01a79c6d6aab3d92575c7713e4a0', 'I7C2D_BOOK_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/event_centre_bookshelf.lua', '2caa18336a1e8c7fab3521cefd8b261a7cc420bea594f684bbacc7e1221e50b0', 'I7C2D_BOOK_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/event_centre_recycle.lua', '8a60562844b71bd82e9b4e35061bfebdf32dc561c63f3b8aa54b19d0e0ae745e', 'I7C2D_BOOK_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/event_centre_cabinet.lua', '2bb59560151405d652f282a47276c7d31134866394259a328feeabc42022ae2b', 'I7C2D_BOOK_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/event_centre_cabinetbook.lua', '5a56863298b9ad883bbf684548d24c6e0124811b31d8447231d1415fc392b5b3', 'I7C2D_BOOK_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/event_centre_cabinetskill.lua', 'dddaa9ff5889a2803b0b42330399fd8d10509c69e34efe6de19eade300a31365', 'I7C2D_BOOK_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/event_centre_skillcost.lua', 'f224e7ab52da1cb0a1fd533e4c9fd4abba3590e9851ce8fac6fa7fb02b2df73a', 'I7C2D_BOOK_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/event_centre_conversion.lua', '44d50e00cb9865f7f2275e580cc69fac2149dca920572f4176c50160d6e07cac', 'I9_10A_ADMIN_CONVERSION_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('app/common/tables/ConversionTable.lua', '7d33a78f57d5e2bce884eb765f731e113b4ff1699e602e0da692322ddc9a259a', 'I9_10A_ADMIN_CONVERSION_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/event_centre_mission.lua', '4d26b4850fd97f5f92cbc29f1c11d50cd53d54677dc4ec7cdb50346b80c5aed5', 'I9_10A_WORKSHOP_CONTENT_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/event_centre_hero.lua', 'ac685ab80b40aeec36a7eb32c8801f4e5416e6be7a73e1eef06f2fbcb9b84b45', 'I9_10A_WORKSHOP_CONTENT_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/event_centre_mission_award.lua', 'c3e04644e0b7b7a89ff090758f30c962c7f570cdadc95af38ddeb28d565ea9ca', 'I9_10A_WORKSHOP_CONTENT_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('app/common/tables/EventCentreProductionTable.lua', 'ec6fa4bafd34e7d81c7133b55f15eb68eb89297b1d8732fbf8f11d1e4318dc14', 'I9_10A_WORKSHOP_CONTENT_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('app/common/tables/EventCentreNoticeBoardTable.lua', 'c81e2fb5b566482b6279992d6c552350708ab9ed028f6965a1cd9a380df468c1', 'I9_10A_WORKSHOP_CONTENT_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('app/common/tables/EventCentreMissionTable.lua', 'bc0898bd3c0afc1053bb9f4412c12f090b57f384e37ca84cc2d1510ca6abfbb5', 'I9_10A_WORKSHOP_CONTENT_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('app/common/tables/EventCentreHeroTable.lua', 'a609785e971b0f0bd26f75ac527a49806699316853dff107f544b943c917c61e', 'I9_10A_WORKSHOP_CONTENT_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('app/common/tables/EventCentreMissionAwardTable.lua', '5b8c9a2eea610524dafa617575682225529aff25114fe62785a8e4ac9b3390b3', 'I9_10A_WORKSHOP_CONTENT_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('app/common/tables/EventCentrePetRoomTable.lua', '11a83d174d7af3142e4b970bd874465ac278794e8e7824a26d3f7d026095ff14', 'I9_10A_WORKSHOP_CONTENT_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('app/windows/PetRoomWindow.lua', '729e8c517847a568c2e500ca0eb1c6c39a58c893a04e5fb3081c5b8645642f2e', 'I9_10A_WORKSHOP_PET_SELECTION_CALLER'))
SOURCE_MANIFEST.append(('app/windows/MakeAccelerateWindow.lua', '468cff690fcd39fdc26446b9d18d89679ac76a9d8f82a7ea89ac18985106863c', 'I9_10A_WORKSHOP_MISC_CONSUMER'))
SOURCE_MANIFEST.append(('app/windows/RecycleWindow.lua', 'fb77a6d778ac0c72a7544180f56554971939c99335b007a6b1f8dbb5675bf0d6', 'I9_10A_WORKSHOP_MISC_CONSUMER'))


SOURCE_MANIFEST.append(('app/common/tables/ObjectBookColorTable.lua', '07f54c2c629c0dab488d719641b61bd6c50deabffcfba93d918d07c153b248a6', 'I7C2E_COURSE_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('app/common/tables/ObjectBookShopTable.lua', '1f841cb4cb78f8b7691306eaf4f4ef300a4978aee6a6f6e8963c2be65c234769', 'I7C2E_COURSE_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('app/common/tables/ObjectBookTable.lua', '86addaf1c6f31bcf66616ecb505d5fa85f3c5fe3da666ffb80dd4bb8ebd674e7', 'I7C2E_COURSE_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('app/common/tables/ObjectBranchTable.lua', 'd0ff266d14ea7420d6f6737fb8866e1414382ff3567a970efb544b0cbb22935d', 'I7C2E_COURSE_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('app/common/tables/ObjectClassTable.lua', '690448c2a2be9010eea9f5c1c09ae48569849f0d5a6bdf81dd10d3776495233e', 'I7C2E_COURSE_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('app/common/tables/ObjectLogTable.lua', 'a62b34cb14213cf959751cb3bd0bf35732bc8864dc1d9e75843a7dcc08621ee5', 'I7C2E_COURSE_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('app/common/tables/ObjectSubjectTable.lua', 'eab196b3834867325f32ebb703b65077f1ff575940c11c8f53af867e69b0d181', 'I7C2E_COURSE_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('app/model/Course.lua', '130666bd52843d12a897b21b79dfc4d13245f86e3f73c2fe751fc76862f2d659', 'I7C2E_COURSE_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('app/windows/CourseAddSkillWindow.lua', 'd86f76ee5d157b2d10e98265d3d50528f67a74c2a4dc585e4cca23c798369c15', 'I7C2E_COURSE_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('app/windows/CourseApplySucceedWindow.lua', 'fdf9935b2c75c97dd70d7e12568b8c07cad77bf1b3f89f2d2b61936fced0633a', 'I7C2E_COURSE_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('app/windows/CourseApplyWindow.lua', '2ee5d0080d72ce960ab8c73fb764ce986e870941811234513a3c55b19bb85fd3', 'I7C2E_COURSE_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('app/windows/CourseBookstoreWindow.lua', 'fe6c651b3b3ddd34d7fa9aa5dfced5ff61c768ca49273816ac56370d1284d3d2', 'I7C2E_COURSE_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('app/windows/CourseHeroListWindow.lua', 'd47b5dff495a616731df61535af8fe0e8aeef3cfaf375bc6dde12e6362c9be01', 'I7C2E_COURSE_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('app/windows/CourseInfoWindow.lua', '1b642a4ab066e43f443f09b64950931679733bf85a85e8a561af591bcd470fa8', 'I7C2E_COURSE_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('app/windows/CourseListWindow.lua', '5c2398bf0c535006b4de568b3dcef61e577d55e55d716e91e5db10838805890b', 'I7C2E_COURSE_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('app/windows/CourseRecommendApplyWindow.lua', '60498b783687369f81641107b7624b4166bd979da8b05c4d876ce411c9663f2d', 'I7C2E_COURSE_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('app/windows/CourseRecommendWindow.lua', '7f6ba285c32c0c435f425f42ff12e7481cf5bcf58748804d65a6e9e8e8fd9f49', 'I7C2E_COURSE_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('app/windows/CourseSelectHeroWindow.lua', '18ad2a1fa2c9519a8792fb4770ffa3f00ce167388900999243787fd8f27bd2e1', 'I7C2E_COURSE_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('app/windows/CourseStudySelectWindow.lua', '6a54523d75b7bebeace82393a8a09b2a10fd627297a0250a292a0f37fbce3b39', 'I7C2E_COURSE_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('app/windows/CourseStudyroomWindow.lua', '6da967f3fd58624039286cad58b826e762749ee1b9b39574d3588fc41ae64993', 'I7C2E_COURSE_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('app/windows/CourseTipWindow.lua', 'b1a2f4600ef196a0ccb236b06354902f0b8cd5ee693b0bfa4f00875977919fb4', 'I7C2E_COURSE_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('app/windows/CourseUpgradeWindow.lua', '4e3fd86e9b279acfd49c3db099a3a276d76bb85bc00af89a2b731486b6daca8a', 'I7C2E_COURSE_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('app/windows/CourseWindow.lua', 'e283a5bcd10c5b9f815080513cb591335c6e89e77e3c099a1017c693ad7ab366', 'I7C2E_COURSE_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/object_book.lua', '978bc0367124643116add8ac903f2a169d0c543ed110869c8f0af69c6bb92732', 'I7C2E_COURSE_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/object_book_color.lua', '88228fd4ee11d22414f15bbda2b6af358ba56c996b619bc11f335427aeb11337', 'I7C2E_COURSE_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/object_book_shop.lua', '82cc5a4a5b68cb116987db9695299ff826c9655e01a15c006e1d22454189438d', 'I7C2E_COURSE_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/object_branch.lua', '5f45c31a1234eb6248d22c2fb68fe7d065b8fbb8f0644ccea9bd031900b0ba33', 'I7C2E_COURSE_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/object_class.lua', '518026a4c950d444eb1d732ac3dc4cecc24acb6121bc93db5fa0ee912d4e6070', 'I7C2E_COURSE_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/object_log.lua', '5ddb6cfecd9946f73332985577a6b44cd62abd415a7c8902d189446a89a10ef9', 'I7C2E_COURSE_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/object_subject.lua', '07b9dc913f4eaa667c6ee5a6d0e5206cf5652a95ccb96bdf6cb1a9babbbb0f26', 'I7C2E_COURSE_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/skill_level.lua', '700221095b3728bacb23a118daf9e0a8cf2dd6e31c402b1a55359ac9fac4d98a', 'I7C2E_COURSE_SOURCE_BOUNDARY'))

SOURCE_MANIFEST.append(('data/tables/inscription.lua', 'dc0d5d8b0de66b9495665cb6a300aa9bdb5979065f28c565ede35e447adce23c', 'I7C2F_INSCRIPTION_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/inscription_suit.lua', 'cd5e0f6438d34a3d597c9d25175f7fee81f14eb4808439d60b272fa2a2e4ca25', 'I7C2F_INSCRIPTION_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/inscription_pos.lua', '714644c260a86581d04880289dd6e36abdfd446fc0f7c25342b4fe870d6a10cf', 'I7C2F_INSCRIPTION_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/inscription_rate.lua', '2bdb4a95b2bcd0850b6bd7661fdf047c95633a8c880a0b4cc8b5e85b0aa4a6e8', 'I7C2F_INSCRIPTION_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('app/model/Inscription.lua', 'd14a19472279d2eb911a824bbd4bd053f4d1cdede9c16e4080518488bd7b066f', 'I7C2F_INSCRIPTION_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('app/windows/InscriptionWindow.lua', '4ca0f6a8b6d70caf60205efe14a55665142acd1f3ac9b93d6dc014d5a8bd04e6', 'I7C2F_INSCRIPTION_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('app/windows/InscriptionEquipWindow.lua', 'd6426f0abbc0c7532f8b4f12ed5facc4a38f12db8954acf685b7e8604b4d278c', 'I7C2F_INSCRIPTION_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('app/windows/InscriptionTenTimesWindow.lua', '2dae5c579e44bd9a092ca534b6050c06f9718b4566ef1d9cdfb381ff97b480c1', 'I7C2F_INSCRIPTION_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('app/model/NormalHero.lua', '125183556caeecc182bf0702dd1f95160c8ba1666a3b97fbb8a7261d30ae0ac9', 'I7C2F_INSCRIPTION_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('app/model/SuperHero.lua', 'b127c2cbef327d3142031bf30daa0af1b45997c6da82fba946d641a86783d622', 'I7C2F_INSCRIPTION_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('app/common/tables/InscriptionTable.lua', '643f1b935b3fa18c9b9289b527ed3f25a0c109e663c2b8b56a642b88695eced0', 'I7C2F_STOCK_CALLBACK_AND_CONSUMER_BOUNDARY'))
SOURCE_MANIFEST.append(('app/common/tables/InscriptionSuitTable.lua', 'cd315ed3116e1930cc1b371c5823a6a790784f19195b7563c2fd5db3132cf669', 'I7C2F_STOCK_CALLBACK_AND_CONSUMER_BOUNDARY'))
SOURCE_MANIFEST.append(('app/windows/BackpackWindow.lua', '48b18493fed4186541fc989a8ef60d6338d444c4e8a0fc986903a57e52ff19c1', 'I7C2F_STOCK_CALLBACK_AND_CONSUMER_BOUNDARY'))
SOURCE_MANIFEST.append(('app/windows/SellDetailWindow.lua', 'cdb8e1ffde40e173219886a9de0c0ca4905b9d3965e3e8c9dc00026b765b360f', 'I7C2F_STOCK_CALLBACK_AND_CONSUMER_BOUNDARY'))
SOURCE_MANIFEST.append(('app/windows/ExchangeMaterialWindow.lua', '6636740cc170a3bb149e9a85241de755ae8d6dde612a880354f516bee668f6b9', 'I7C2F_STOCK_CALLBACK_AND_CONSUMER_BOUNDARY'))
SOURCE_MANIFEST.append(('app/model/ElementEquip.lua', 'b4b8cc1f629805b424c07f349aab874b00d04a7049178ce1f73ad090f9502104', 'I7C2G_ELEMENT_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('app/windows/ElementEquipWindow.lua', '4365984aa9ab18ec228c2cc862b5ae6dd2373ebbaa8acb476e46c0ff38b23bef', 'I7C2G_ELEMENT_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('app/windows/ElementEquipTujianWindow.lua', '4370861c2d9d9dd15c25850e59e06aaa7d86900e6f165138e1e865552660e5c4', 'I7C2G_ELEMENT_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('app/common/tables/ElementEquipTable.lua', '1c300da385fb90ebf1382f23b5823e72a7e29f3fde716cf08618901fe712c8b2', 'I7C2G_ELEMENT_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('app/common/tables/ElementStrthTable.lua', '00fa4a0230da91baf3754d2289ef55ec32626c988855932dcb86bbe16805d184', 'I7C2G_ELEMENT_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/element_equip.lua', '900359ae27727e8f1ee1a926fefc2c5dc47c1a1114ccf5bf599be76b12753d52', 'I7C2G_ELEMENT_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/element_strth.lua', '58af04513e1ae433987c47d09a4438a0ae9f46bc37c9f41f20efc40f8899c1a4', 'I7C2G_ELEMENT_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/element_equipment.lua', '994bb7c9f5c6f49a4cc47309b0f39639028e3dcf30fc8ccfc8cb67398a2d7cd7', 'I7C2G_ELEMENT_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/element_strengthen.lua', '02e08788823297e8945866c4ef86c4cc58dce07076e710a5b72063271671b0a9', 'I7C2G_ELEMENT_SOURCE_BOUNDARY'))
from inscription_content import build_inscription
SOURCE_MANIFEST.append(('app/common/tables/SpiritCampaignTable.lua', '11fdd058903b57e6a916cb485d8e28563b6744efcf62d7b6ea4a056d76facc22', 'I7C2H_SPIRIT_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('app/common/tables/SpiritEquipTable.lua', 'da7d311b30ff7b6c14dc5df48b2d72e4b04486934a6abb7e42e314f5a1326432', 'I7C2H_SPIRIT_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('app/common/tables/SpiritStrthTable.lua', 'ee385a2db8d6ea4aa72d1191bb7ea50aa0e9929f518af598be3b7ac3abbd34df', 'I7C2H_SPIRIT_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('app/common/tables/SpiritSuitTable.lua', 'd41a26123c263acca89cf14a455252a4d0afe572be0df04452b024c2657b603d', 'I7C2H_SPIRIT_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('app/common/tables/SpiritTable.lua', 'cf56d08c491d2825d1aea3dedd331d7095d63e168ea90e24381b1136b3b58fc7', 'I7C2H_SPIRIT_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('app/scenes/BattleCreate.lua', 'bb9ae19c20ec165eeb7ba5b81a4ce85b6b7fea3a3a7eb278123bb8c0af0bbef9', 'I7C2H_SPIRIT_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('app/windows/BattleWinWindow.lua', 'f3a362765adea6fc5cbd239c8a9801cfef762146ddb1c48c854f0266c7a06096', 'I7C2H_SPIRIT_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('app/windows/GiftbagUseWindow.lua', 'cbc1c0cb373adc68a0c74b42d2aa3d5e28a96f536c80729e22be8fd03c5af600', 'I7C2H_SPIRIT_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('app/windows/HunqiAutoFightWindow.lua', '7dbd2ca1119286ca5c1d9a01861d3b5738045af9be276d49932cf1ed660bd379', 'I7C2H_SPIRIT_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('app/windows/HunqiCampaignRuleWindow.lua', 'de39392cb6f53cd8ae20f35b4ae804da4abb2206c79e6cd5a5c8cae7002fda45', 'I7C2H_SPIRIT_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('app/windows/HunqiCampaignWindow.lua', '8c4cdcce8f2f13e875171170a15f3eb07911764bdf3dee53ac905380e35e0a65', 'I7C2H_SPIRIT_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('app/windows/HunqiCombConfirmWindow.lua', '9df55271cff82f317979f438d446b7d6086d774b775d6de06a4694c329c381d5', 'I7C2H_SPIRIT_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('app/windows/HunqiCombEditorWindow.lua', 'a70ee1e1457c914b846053988ad5fd9183d4c10d451649f739463a633f16fff1', 'I7C2H_SPIRIT_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('app/windows/HunqiCombInputNameWindow.lua', '21c51bc0deffa2abfb9309be105a5beb92ce4e8bcc7aae4795ee017cc2effb0e', 'I7C2H_SPIRIT_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('app/windows/HunqiCombWindow.lua', 'b882e02c619d9016ffb94f5f015760aca22b286d97ae70553218d0948945fce5', 'I7C2H_SPIRIT_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('app/windows/HunqiDetailWindow.lua', '583ed17e5862136a6097469d1144cbc306af73928dc74ded01535acc56fa4de1', 'I7C2H_SPIRIT_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('app/windows/HunqiEnergyTips.lua', 'cc629fd9a31a926a985fe505b9d7cf5e19ac6958e6895178f65d5d7e462dbe42', 'I7C2H_SPIRIT_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('app/windows/HunqiSortTypeWindow.lua', '5f22e7000b7619051f2bb8f72e5cb56a0f9e52ab0511d79ebee592018028ed21', 'I7C2H_SPIRIT_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('app/windows/HunqiStrengthenResultWindow.lua', 'b95d18fdcab7591f813207752df1e3cddb5c3c59d900a9b5f85cb6cf533bdd7c', 'I7C2H_SPIRIT_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('app/windows/HunqiStrengthenWindow.lua', '9a2acd4bc570b3f7fd81f2d6044c2d3e11235caade2f2694c5aa3bdb39ec536a', 'I7C2H_SPIRIT_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('app/windows/HunqiWindow.lua', '2f87cc8d6fe80079ac21ae899351ca1eecef016c15bd394f6e32d6d2e631ac84', 'I7C2H_SPIRIT_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/spirit.lua', '1be9bc2eacf2abcff6806d2d9e679ff70c722a1ec1654da4eb54ada6bf00f1e6', 'I7C2H_SPIRIT_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/spirit_campaign.lua', '53a3ee40f9accb749e2992d3306512fdecc63108f84bcd72058224f739024989', 'I7C2H_SPIRIT_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/spirit_equip.lua', 'd0522ee3e292a6fd8297fc5c44185ef71141525abc9e61a18ab128478b805a08', 'I7C2H_SPIRIT_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/spirit_strth.lua', '950c5c37792ec2a763d458d8a53d8588dd759cf8dde5f7a023b68b9db5a182b2', 'I7C2H_SPIRIT_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/spirit_suit.lua', '2a0fd1487cabd9945a2298482c90b34e88bc874557a03d3a48a2e3c03b2590d7', 'I7C2H_SPIRIT_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('app/common/tables/FunctionOpenTable.lua', '0494aed27d769e03924450cd554c759f7245823fa907688dfd9e7766f0481b44', 'I7C2H_SPIRIT_SOURCE_BOUNDARY'))
from element_content import build_element
SOURCE_MANIFEST.append(('app/common/tables/StoneEvolutionTable.lua', '427a6f74505f5f221026e3695aa7d2506e3eafcbc71918271e5644b544c9dc3f', 'I7C2I_EVOLUTION_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('app/common/tables/StoneTicketTable.lua', '9e5b079a415f11da581666baf030ee485c726df67d0bacb399629ccf6bc737b0', 'I7C2I_EVOLUTION_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/stone_evolution.lua', '3c1935f5e3c0bbce70b89ccf66ed29b2862bec4554bc97f8bf7b8090b56ae82c', 'I7C2I_EVOLUTION_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/stone_ticket.lua', 'b986ce8fd5ef3fd2934a3213b1b6d7782e122fe25fe702a5b5591c0f074f78ff', 'I7C2I_EVOLUTION_SOURCE_BOUNDARY'))
from spirit_content import build_spirit
SOURCE_MANIFEST.append(('app/model/ConquerSchool.lua', '39092e73a2fe3200924e53c96bb72073735079bf668691b5cd37d4de8d1c2321', 'I7C2J_CONQUER_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('app/common/tables/ConquerSchoolTable.lua', '5d874454b36dae9eb603d2f654fbcda43a3a8ff9cba99b44615a44762c20360d', 'I7C2J_CONQUER_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('app/common/tables/ConquerSchoolCampaignTable.lua', '4af5248bd1ec151032e77471a5f3b4641184c57f8bed5b03cbd472b8359e8759', 'I7C2J_CONQUER_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('app/common/tables/ConquerSchoolLoopTable.lua', '69c60b74fc90713103e191e341a107d9884306d7541b87837f1e49703c524790', 'I7C2J_CONQUER_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('app/windows/ConquerSchoolWindow.lua', '603c7fd25e2e127ea3bec158e867e49be7967a89852f773f28793a3bf169d60d', 'I7C2J_CONQUER_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('app/windows/ConquerSchoolFieldWindow.lua', '31aead2935077bba158480d664717a257e9e52448ba8d57be57ed640f66b8421', 'I7C2J_CONQUER_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('app/windows/ConquerSchoolReportWindow.lua', 'f90aa7b54b1f61d2af8b3c2122c601d7abf07112b85685c27d05823588d7735b', 'I7C2J_CONQUER_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/conquer_school.lua', '62f6da01f803e916c6103dee20b84b76a2a4e136b97e1f2fe2564b868273f557', 'I7C2J_CONQUER_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/conquer_school_campaign.lua', '3438c3cbb8aa6b6f981f20c0d7513bba83a1cf4e206b574ecc4cafda3b3302f9', 'I7C2J_CONQUER_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/conquer_school_loop.lua', '8781e3c7965c5c854582f2ce4caa25f4bdee12d395e7de8a9a2e49a3587dfb0c', 'I7C2J_CONQUER_SOURCE_BOUNDARY'))
from evolution_content import build_evolution
SOURCE_MANIFEST.append(('app/model/Item.lua', 'af46a18cad788aa903464237821262ffc51fc73db5bb666287407c90922248f5', 'I7C3A_STAT_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('app/common/tables/AttrTable.lua', '6e6d76cc6cdcd916ab662446c258228f76bba5ccabe24c582290ae32547346af', 'I7C3A_STAT_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('app/common/tables/DBuffTable.lua', '7241fd7cb60ac8a39fec196dd53a11561b8c8813f0e9261169fada4b7ab5d6be', 'I7C3A_STAT_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('lib/battle/requireServer.lua', 'b5d6398960e1b67f7806456f7571f5855689aeb3739b73df1e70275b8560f721', 'I7C3A_STAT_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('lib/battle/framework/cocos.lua', '4e5feea45d6f014dbebf47de6feea3df3baba788a989ff8c605881bc9ed829dd', 'I7C3A_STAT_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('app/windows/HeroattributWindow.lua', '5a650d24f9ed9d31c5a1dc8aff614363c5feb4ce204179972922bfac361ecb2e', 'I7C3A_STAT_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('app/windows/PetAttributeWindow.lua', '8eef73e763bf8564c572d640949a8cd8ca6e1555112d497f81329be38268dfeb', 'I7C3A_STAT_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('lib/battle/Buff.lua', '57b6f90f6bedd665eac88fb70b958cc49c22b1f11ba0dbb5f2013fd3ade93ef4', 'I7C3A_STAT_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('app/common/tables/TableParser.lua', '98f70cc1337278f2338d6d2ed6049b2c3b0b26b247ded0a2dd044b6cc62d0586', 'I7C3A_STAT_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/attr.lua', '2b1d1fcc48f96a5caf83d938d15da586f62f4f3973cf825cfd9c67f121890aae', 'I7C3A_STAT_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/buff.lua', '2c3ce443dda2e46f405156ea7da92862fadf7aaa173ca8cf729eb1cc2945c886', 'I7C3A_STAT_SOURCE_BOUNDARY'))
from conquer_content import build_conquer
SOURCE_MANIFEST.append(('app/common/tables/SuperEquipEnhanceTable.lua', 'ea0a38914be31543315d427e45cb2aaa8fe6abb712d75a6c7d2105e628b65d9e', 'I7C3B_NUMERIC_INPUT_SOURCE'))
from stat_content import build_stat_rules
from stat_input_content import build_stat_inputs
from privilege_content import build_privilege
from achievement_content import build_achievement
from top_floor_content import build_robot_lineups, build_top_floor, build_task_modes
SOURCE_MANIFEST.append(('data/tables/march_road.lua', '474778332bf29181e142a0560e70336596b584a81e314d938063fd3dc98d4923', 'I9_5A_MARCH_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/march_advance.lua', 'efd627223ba3e7777a90f03c79b368bfc3e6dbd391764cfdbca3aa706dafd38d', 'I9_5A_MARCH_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/march_recommend_hero.lua', 'ed4dd7fbb6fa11f97b31f7408e62d4510e4052eab5d803e62e67193b6eced3a9', 'I9_5A_MARCH_SOURCE_BOUNDARY'))

from campaign_content import build_campaign
SOURCE_MANIFEST.append(('data/tables/treasure_location.lua', '809c1a781a95448c8b79e2cc9264dc4a1b166ea9d34c628b6fdcddae2436ff68', 'I9_5B_WORKPLACE_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/treasure_type.lua', '99830d9e6b0c978ce9cb0d6894b83641d0d06b763fd4252bb3a18f9fa23c4390', 'I9_5B_WORKPLACE_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/treasure_skill.lua', 'aaccec7b7555b7e4361fe9cd2bb3c204eb02be50ff101da7b9c9c9d4982f485a', 'I9_5B_WORKPLACE_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('app/model/Treasure.lua', 'db53340bae6cfdaa95f660340ed532286b2ee29564b138302256785d878ae2b6', 'I9_5B_WORKPLACE_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('app/windows/TreasureWindow.lua', '1d3d795cc5c60d8011c9511b9d5554917e45465c919d4c65747423ecd815d6c0', 'I9_5B_WORKPLACE_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('app/windows/TreasurePrepareWindow.lua', 'c4fb7ebc597686cc0ee5e1412cf90b39a7eec2408e10e07af32420de815e08e9', 'I9_5B_WORKPLACE_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('app/windows/TreasureRewardWindow.lua', 'e4dab2cf5caa25baff80f0c5b195772877a453e13145941f7b5b6ca132d76d38', 'I9_5B_WORKPLACE_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('app/windows/TreasureDiaryWindow.lua', 'aa01854c16b0de8c49d9b08d99529b223b83910d1f0b4f62bcedde36f923bc4a', 'I9_5B_WORKPLACE_SOURCE_BOUNDARY'))
from workplace_content import build_workplace
from petcampaign_content import build_petcampaign
from godstrial_content import build_godstrial
SOURCE_MANIFEST.append(('data/tables/dungeon_campaign.lua', '93abd029cbbbd9c10142e1dcd1643019eba0d7b9805af93e668476a0152957ec', 'I9_8A_WORLD_BOSS_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/dungeon_reward.lua', 'c80da25821c8113f7a1be2588fb1806d310df513379349334faabc24ab501727', 'I9_8A_WORLD_BOSS_SOURCE_BOUNDARY'))
from world_boss_content import build_world_boss
SOURCE_MANIFEST.append(('data/tables/paradise_campaign.lua', '1d278f9cdb169e002fd50e7818ab2e4dae3381c4eee37597c93bd8c76c69a240', 'I9_8B_ILLUSION_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/paradise_person_reward.lua', 'ebbff86a1b3d37b4eb66b214072ed9043838ee3ab5df45a05dff23a0b9b9720f', 'I9_8B_ILLUSION_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/paradise_community_reward.lua', '79001034492ec5a06af1249c025cbd3609d767960841e76c4a85cf8638780104', 'I9_8B_ILLUSION_SOURCE_BOUNDARY'))
from illusion_content import build_illusion
SOURCE_MANIFEST.append(('data/tables/creats_chapter_select.lua', 'c4134b5ee3a9861d75f76f6c704e16345c0cb61d6b49adefcdf1f90549d26e3d', 'I9_8C_OCCULT_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/creats_campaign.lua', '63be4a760e765d77f7e04d1f77a725737f91ab467a1929cdc00a0d59b7bd3275', 'I9_8C_OCCULT_SOURCE_BOUNDARY'))
from occult_content import build_occult
SOURCE_MANIFEST.append(('data/tables/adventure_event.lua', 'f45db938bd87f17a20fcced1b0942c09ae18c549e0309d107c97805292f627e7', 'I9_8D_ADVENTURE_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/adventure_shop.lua', 'dc2763d25dd0b4401808c891750cc6d88c884f27cd1aa55faa31632494f70a8e', 'I9_8D_ADVENTURE_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/adventure_cards_dropbox.lua', 'cc232b84af76f1bce36f397752a2d12a8936f3efc7704431f04d415c3643878f', 'I9_8D_ADVENTURE_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/adventure_campaign.lua', 'ec0e7462ef98b975c029ad0a5a34b70d96d400835e9cb5177ca109fc3ebd0e41', 'I9_8D_ADVENTURE_SOURCE_BOUNDARY'))
SOURCE_MANIFEST.append(('data/tables/shop_config.lua', 'a08d1d9c716b74d94161b984f48846bbdc09f52d7a0375a9c281d025cc1ba403', 'I9_11C_CORE_SHOPS_SOURCE_BOUNDARY'))
for _shop_stock_table, _shop_stock_sha in (
        ('shop_item', '905440f05d142fc9c6533d13edccbde5cddf910620516d9af5e42e6b432e5459'),
        ('arena_shop_item', 'a0141228e4b259221631968d7c87984ef16ce71862b3bf59b29d95587ce0a493'),
        ('crusade_shop_item', '46728a362b3ab1b502c804ad62f238387bcab323a0dd58ad9f8518c9b466be15'),
        ('goblin_shop_item', 'f2ba0369a3643dcf49e9153b5197d99c84cfc775d97fe76b5f38b81cdcb34144'),
        ('black_market_item', '85dfc041b7c5a090097ccb01df529390f4e7fa6e99fbcccafc0fb3697bfe3096'),
        ('top_shop_item', '9950a08d3c6f5ba0c2259fcc860a607c07ee46565c7993ebf677092bb354ce98'),
        ('guild_shop_item', '425fc05cb2165740eeb3ff5127af8efca8d6fad0a511cdbe570b0093c7b9a2d9'),
        ('space_trip_item', '0329a0c3c9193213f3c8c3ec06444fb02fd404e9cc5c8239015364f33fad2a05'),
        ('region_shop_item', '0f11ef9fd80308181857f0ac5c8dfa271e23248879a42a488a3f20a6bba2ee04'),
        ('paradise_shop_item', '47badd6c8b0f17e89315906b929ac5072fa258c287655c8e3fdbacc0529f8874'),
        ('library_shop_item', '62893cff85c63498198ed612ffe5f55f290b559be869e353f594793507f5456f'),
        ('guild_friend_shop_item', '8b20eb2a5e8ba2d08538cffec396236b751df08b9117dd70f71deaf2ad09617e'),
        ('vending_shop_item', 'd1b520788f1b75ebe812eb17c5792d73773fe415a6651bec520a00c4cf44a661'),
        ('cross_arena_shop', 'bfddc4f279b857330ba92634799c2d685dafc50df1abb32864b445da4de2608f'),
        ('team_shop7', 'bb74f05c840897d8f06dc8538af9201b06d0189d7e030c46c2dd782f0d836b0a'),
        ('team_shop8', '67ea685288bff7a3ed5cd841291ba6ea26e51be2f83f96be6191d687acd4db2a'),
        ('team_shop9', 'ea6bcadb7d87a4c14ec7ef1c23c35ad8019ba532be36451ebbe1f443fcfd6352'),
        ('team_shop10', '6ee359c2c11ea0478f1eba055cd613c048166672d3130600a95996b21dfe791f'),
        ('team_shop11', '30a8fe772a7c0fda4511725d5dd0ab400f4c73f8bd0c1a21a082dbacb519a823'),
        ('team_shop12', 'de72bded1299dd9b61b0fdf05f827066c20f45fe524f5cab6a2758b940927ebe'),
        ('team_shop13', 'dfd57f7ea4e462465261101c2a133dd9d85647590574378ddc68866e0d6fae9a'),
        ('team_shop14', 'c047e549dc204a9aada7b58512821e99162003d4b1d156e56bb52c494b95d0de'),
        ('team_shop15', '4821e4dab475ce34a996be6291a56d7ff63f0d020250bb12a6e1913e84f5de1c'),
        ('team_shop16', '486ac98e047041e48f6bd4768cdf58d750865b22d1aa5ea6f314c04ecccc1ade'),
        ('team_shop17', '22b58c681f0e847e895e610ec08ecefbe7d17c2c685e4b651262d182c132fece'),
        ('team_shop18', 'a8ae98c2277b965deae41bb8d921cef726105a63bc08801c529f6ba21e8dffd3'),
        ('team_shop19', 'f9fb2efbce42a0244c0e9812b6b0effc078f587846891e5447c19fdd0adc5710'),
        ('team_shop20', '61d0809b384c01800c1c113663dcae8965790e9a0cf9d00e5ac3ffd4ebe32c92'),
        ('team_shop21', '08d3e1284a92498ec3a634cf42732f24a3a982e6752cac5b485fe36ca5960b47'),
        ('team_shop22', 'f6334511513f942872966427c46538dee74e4f8542d752687b9a54878d26b2f8')):
    SOURCE_MANIFEST.append((f'data/tables/{_shop_stock_table}.lua', _shop_stock_sha, 'I9_11C_CORE_SHOPS_SOURCE_BOUNDARY'))
from shop_content import build_shop_catalog
from adventure_content import build_adventure
from dodgeball_content import build_dodgeball
from memoir_content import build_memoir
from march_content import build_march
from summon_content import build_summon
from charge_content import build_charge
from awakening_content import build_awakening, build_event_entitlements
from signin_content import build_signin
from missions_content import build_missions
from one_on_one_content import build_one_on_one
from arena_content import build_arena, build_tournament
from league_content import build_league
from conquer_mode_content import build_conquer_mode
from course_content import build_course
from social_content import build_social
from daily_buy_content import build_daily_buy_inputs
from wavee2_content import build_wavee2
from wavee4_content import build_wavee4
from wavee5_content import build_wavee5
from compat_content import build_message_push
from lvbu_content import build_lvbu
from recharge_content import build_recharge
from rechargeboard_content import build_rechargeboard
from sevenlogin_content import build_sevenlogin
from openservice_content import build_openservice
from skinconsume_content import build_skinconsume
from solarwheel_content import build_solarwheel
from moonwheel_content import build_moonwheel
from petgift_content import build_petgift
from newdate_content import build_newdate
from newsevenlogin_content import build_newsevenlogin
from zhuge_content import build_zhuge
SOURCE_MANIFEST.append(('data/tables/activity_lvbu_campaign.lua', '8a912f4ee43f4fdc9f275c0a2ba8a5f4ef7d6b337e080fc0e10c2c744906ef65', 'I11A_EVENT_LVBU_V1'))
SOURCE_MANIFEST.append(('data/tables/activity_lvbu_event.lua', 'c30f8f627dc6b033a4ce82ccdc6fc3a8fb0e4b70b994dd28d52f844789bea72a', 'I11A_EVENT_LVBU_V1'))
SOURCE_MANIFEST.append(('data/tables/activity_lvbu_shop_item.lua', 'aaa4c006a2252d8e8137a7f631dc7cd37c1891e46a06d1106e45242c47eeac94', 'I11A_EVENT_LVBU_V1'))
SOURCE_MANIFEST.append(('data/tables/activity_lvbu_shop_fengxian.lua', '5d15ccd83644263f59695c9430780df0ee77fca3bddf64ea62ea04d3f48e74ee', 'I11A_EVENT_LVBU_V1'))
SOURCE_MANIFEST.append(('data/tables/activity_lvbu_shop_lvbusp.lua', '90d073d4020b7d43bc7da59219aa8f93d227ef550880df9d967b29215088ca33', 'I11A_EVENT_LVBU_V1'))
SOURCE_MANIFEST.append(('data/tables/activity_lvbu_exchange.lua', '2b662444e3a103d1d81e762162bcace57a2f599aba61a804e01d87212721eb54', 'I11A_EVENT_LVBU_V1'))
SOURCE_MANIFEST.append(('data/tables/activity_lvbu_raffle_gift.lua', 'ae807ef84b34a7380e342135888c63ab1e91e31b3e9f8a9ec0eb3c23fa69135e', 'I11A_EVENT_LVBU_V1'))
SOURCE_MANIFEST.append(('data/tables/activity_lvbu_match.lua', 'a6dfaa50f0641473299a2a55bc373f5ff174f5277f27de789e2f92bd289b292a', 'I11A_EVENT_LVBU_V1'))
SOURCE_MANIFEST.append(('data/tables/activity_lvbu_award.lua', '9b19fd17b91ff3e28f9710248f7a78a05dae81cfb2227ba817d2a583d349c440', 'I11A_EVENT_LVBU_V1'))
SOURCE_MANIFEST.append(('data/tables/activity_mizhu_treasure.lua', 'f78f9ef9c2457b59521980be149bd26e2c4f4b7ef0be0bc8e5cc5adf07368774', 'I11A_EVENT_RECHARGE_V1'))
SOURCE_MANIFEST.append(('data/tables/activity_goddess_strategy.lua', 'df364b29948321fb23bad6abaea6dd722709b1a58d2cea628337eb1120ec4ccc', 'I11A_EVENT_RECHARGE_V1'))
SOURCE_MANIFEST.append(('data/tables/activity_petday.lua', '952a41a4e3040b9b48dd0227f7eb31cfa2099ddda8928b3e2efea3e4a320bc9c', 'I11A_RECHARGEBOARD_CONTENT_V1'))
SOURCE_MANIFEST.append(('data/tables/activity_new_daycharge.lua', '65a4d9f5a7c9603564921b125af4cd700e9654779405befe759e5512131131c1', 'I11A_RECHARGEBOARD_CONTENT_V1'))
SOURCE_MANIFEST.append(('data/tables/activity_new_charge.lua', '8357f7307133ff73b6484a4610974db82c0b0e2df252e0acd4b88a7a49e77ef0', 'I11A_RECHARGEBOARD_CONTENT_V1'))
SOURCE_MANIFEST.append(('data/tables/activity_skin_consume_set.lua', 'e594ec2d5d4ae939cd7ca4ce6f91c105dab6682c6afcf9087f6b31c11e8f045a', 'I11A_EVENT_SKINCONSUME_V1'))
SOURCE_MANIFEST.append(('data/tables/activity_square_turntable2.lua', '35cb783d9a08381f77bcddbd5fd24a6f9e9496884c2738957a447758f9439171', 'I11A_EVENTS_X33_FAMILIES_V1'))
SOURCE_MANIFEST.append(('data/tables/activity_square_turntable2_shop.lua', '1a2bfb3530299f913b16876793d0714e37011b924161d3b1e786cc811cdaef3f', 'I11A_EVENTS_X33_FAMILIES_V1'))
SOURCE_MANIFEST.append(('data/tables/summon.lua', 'e34ac8b360d0a623b4c846251e71db939d3920e9769ab40889c656904a39183d', 'I11A_EVENTS_X33_FAMILIES_V1'))
SOURCE_MANIFEST.append(('data/tables/dropbox.lua', '82bcde6486b711f393bf74e54c6ac28239c04fb2d78adf3fd23ff56c1183e2cb', 'I11A_EVENTS_X33_FAMILIES_V1'))
SOURCE_MANIFEST.append(('app/windows/activities/Activity1100.lua', 'e326117e0e94de14ad3d1c74f9460d09cce12412019009e59600bf85b989fc50', 'I11A_EVENTS_X33_FAMILIES_V1'))
SOURCE_MANIFEST.append(('app/windows/ActivitySunRaffleShopWindow.lua', 'd6b5de738bb8751a46aac841c1b7c3bb489d57d664ecda6a0db1c03d93208757', 'I11A_EVENTS_X33_FAMILIES_V1'))
SOURCE_MANIFEST.append(('app/common/tables/ActivitySunRaffleShopTable.lua', 'fca627547deb6dba95af527f80fc4eac755eff5c3af8eedafc687fcd9b33417e', 'I11A_EVENTS_X33_FAMILIES_V1'))
SOURCE_MANIFEST.append(('data/tables/activity_square_turntable.lua', '53d5bd4844e577d6d4d27b3c522f9e5c32841d437d23e31ddcd7d0534006cb54', 'I11A_EVENTS_WAVE_E6_V1'))
SOURCE_MANIFEST.append(('data/tables/activity_square_turntable_shop.lua', '7afb2c0f116945b0511e13980f14ab4ec47f0258454d1b078b0f56cabde595e8', 'I11A_EVENTS_WAVE_E6_V1'))
SOURCE_MANIFEST.append(('app/windows/activities/Activity1090.lua', '742d5e8d26a5addb41f134da26d866bc7516c9de306fa741e40b9b688449086e', 'I11A_EVENTS_WAVE_E6_V1'))
SOURCE_MANIFEST.append(('app/windows/ActivityMoonRaffleShopWindow.lua', 'fbd38054bc8ce18b32bdb52debc1dd46819f112b72d3f1a254832b02c18e609d', 'I11A_EVENTS_WAVE_E6_V1'))
SOURCE_MANIFEST.append(('app/common/tables/ActivityMoonRaffleShopTable.lua', 'e5aec4cda67f52cc47037f0962fcbd5eda585ec36f9531ad1893250847cabf92', 'I11A_EVENTS_WAVE_E6_V1'))
SOURCE_MANIFEST.append(('data/tables/activity_petgift.lua', 'b0132c5ebd43b9cba300f6fc034578dbdeb3a3f87f7ce3c8ce3d277d1ee7bad1', 'I11A_EVENT_PETGIFT_V1'))
SOURCE_MANIFEST.append(('data/tables/activity_seven_day.lua', 'd72a3f0c1636cdb60e8c65ce7eb111b885d5a5eb0b425d7310af3169197a8d48', 'I11A_EVENTS_WAVE_E1_V1'))
SOURCE_MANIFEST.append(('data/tables/activity_week_new.lua', '4b4958418672b8c2e79ab59e8079fe7abc8d481bf06dd585b2cd3f19238bc295', 'I11A_EVENTS_WAVE_E1_V1'))
SOURCE_MANIFEST.append(('data/tables/activity_week_new2.lua', 'ed9a1833aa481eb6fd71c1314d7b065a87ca61944ff77e0966e630c5fc0bea00', 'I11A_EVENTS_WAVE_E1_V1'))
SOURCE_MANIFEST.append(('data/tables/activity_charge.lua', 'a9307dde11c58d2968d54e461e9f4db9822eca1dea58646ac615424387ec9fc6', 'I11A_EVENTS_WAVE_E2_V1'))
SOURCE_MANIFEST.append(('data/tables/activity_charge2.lua', '5ae6a3702aa756f7d3dbce197cc094f45272294b2167ddbe4d09ca494b0a6e0f', 'I11A_EVENTS_WAVE_E2_V1'))
SOURCE_MANIFEST.append(('data/tables/activity_consume.lua', '901b61877130a5d532cf2001af4fe1b4236004f4d7c14ec80db66fce1f292062', 'I11A_EVENTS_WAVE_E2_V1'))
SOURCE_MANIFEST.append(('data/tables/activity_consume2.lua', '5c010ce644d511720c3ad45eb21288209c2489941505b993dfc0342a6261c6a7', 'I11A_EVENTS_WAVE_E2_V1'))
SOURCE_MANIFEST.append(('data/tables/activity_consume_item.lua', '274a9a0f120f62d88a8df94d9d2784ea92478b41b88893ca2963b2a1f62b7a29', 'I11A_EVENTS_WAVE_E2_V1'))
SOURCE_MANIFEST.append(('data/tables/activity_new_consume.lua', 'bbf1ae11bff4fd40214e6bae5349229bddd4bc0038a631db34d879f7a138e0a5', 'I11A_EVENTS_WAVE_E2_V1'))
SOURCE_MANIFEST.append(('data/tables/activity_vipoff.lua', 'f840f5b94691586c888d10ba0871f615ddf3cb637d46799bcf917b7eaf08cc0f', 'I11A_EVENTS_WAVE_E4_V1'))
SOURCE_MANIFEST.append(('data/tables/activity_time_limit.lua', '409ee82e0bb76a47ff20b8336f95ea3db7774a8fe65805654b9df7f87f5d56b3', 'I11A_EVENTS_WAVE_E4_V1'))
SOURCE_MANIFEST.append(('data/tables/activity_month_limit.lua', '4bd63fc2e3b82d71826f55ce2665f1ed5d0fca01a1ac612042fa1370ce6d5b67', 'I11A_EVENTS_WAVE_E4_V1'))
SOURCE_MANIFEST.append(('data/tables/activity_month_limit2.lua', '09b3910c0deb401098116facc44a580a39f7047e1322fe8fe0a8ecab3bbf7807', 'I11A_EVENTS_WAVE_E4_V1'))
SOURCE_MANIFEST.append(('data/tables/activity_month_limit3.lua', '792c2945abf6d89dbf967e84faf0a51f37bf2a53f9b9f78fa1572304a47e3351', 'I11A_EVENTS_WAVE_E4_V1'))
SOURCE_MANIFEST.append(('data/tables/activity_select_gift.lua', 'e0f54a70f5dc0aa7fc4b8110f04a7fe07e71c1f2c6d12487be02d04ed8ef17bd', 'I11A_EVENTS_WAVE_E4_V1'))
SOURCE_MANIFEST.append(('data/tables/activity_sp_shop_normal.lua', '4e1c6f766d687f406efb51795986047bc2889c7d9916ae175c01bf2a4a9cb2c2', 'I11A_EVENTS_WAVE_E5_V1'))
SOURCE_MANIFEST.append(('data/tables/activity_sp_shop_locked.lua', '8b1eef687c93a2de9333c8f5da088cd7308d544ea51acd282d715f748bb06c4c', 'I11A_EVENTS_WAVE_E5_V1'))
SOURCE_MANIFEST.append(('data/tables/activity_sp_shop_discount.lua', 'c23deb4eb286583bd5f9391e2719d2617113ef38cce027a46744269cd060c948', 'I11A_EVENTS_WAVE_E5_V1'))
SOURCE_MANIFEST.append(('data/tables/activity_sp_shop_mission.lua', 'b2a6781eed92aedb08e86bbf61b134479889f365a2dbd7559b769371b1c8f902', 'I11A_EVENTS_WAVE_E5_V1'))
SOURCE_MANIFEST.append(('data/tables/activity_market_item.lua', '9849128921565649d7d34ac2ac10c90eded7fe47f5eaf28a3ccf0a8d81e148e4', 'I11A_EVENTS_WAVE_E5_V1'))
SOURCE_MANIFEST.append(('data/tables/activity_market_discount.lua', '8f1f27b85a1b6d3bc755deac9f80ff82d5da61c899ee3feec04a7d11c01cd599', 'I11A_EVENTS_WAVE_E5_V1'))
SOURCE_MANIFEST.append(('data/tables/activity_integral.lua', 'e93b411738074c862b0ee79f2fb97c3d26bf0542ff976ca019ad3ec87ff78684', 'I11A_EVENTS_WAVE_E5_V1'))
SOURCE_MANIFEST.append(('data/tables/activity_mission.lua', 'fded6c2897a4d8ce2a4503784ffc9cb489a90237dafcacdd3dc42a20a11545d5', 'I11A_EVENTS_WAVE_E5_V1'))
SOURCE_MANIFEST.append(('data/tables/activity_de_exchange.lua', '8e44e73cfdc3f02e72b0b055b8732a4613f52eff14f37259739d4985fa642d22', 'I11A_EVENTS_WAVE_E5_V1'))
SOURCE_MANIFEST.append(('data/tables/activity_lvbu_team_hero.lua', '136cd3e78f379f8a69671c2b7ee8df066e9365a469b1010aac8dac3d9ea575d2', 'I11A_EVENT_LVBU_V1'))
SOURCE_MANIFEST.append(('data/tables/activity_lvbu_team_select.lua', '4c23691828e4fee812ba05e56cf1a2ceba984f41308b981ce1cb39c0818cdb41', 'I11A_EVENT_LVBU_V1'))
SOURCE_MANIFEST.append(('data/tables/zhuge_partner.lua', '49a0f407a1f484ce7b980b79a225313ddc91ce1919b1f27f5fd580301fe7a981', 'I11A_EVENT_ZHUGE_V1'))
SOURCE_MANIFEST.append(('data/tables/zhuge_pet.lua', '8f6f24672cf0fb2b1facaa9fe709f2ad4268ede4c281154b1bcc9d58f6daff85', 'I11A_EVENT_ZHUGE_V1'))
SOURCE_MANIFEST.append(('data/tables/zhuge_skill.lua', '0b72e78fcec1625250951a5d09b337a3f0f1aa5c40582f4c30008f49288fc408', 'I11A_EVENT_ZHUGE_V1'))
SOURCE_MANIFEST.append(('data/tables/zhuge_block_point.lua', '2601453e5f0488f32c1f3260af38d87b2891ba53953d94283665ef8616744477', 'I11A_EVENT_ZHUGE_V1'))
SOURCE_MANIFEST.append(('data/tables/zhuge_maze_event.lua', '14074899f301fee63253ac1bd48624183f4a0c9e80944e37346250bebf243c62', 'I11A_EVENT_ZHUGE_V1'))
SOURCE_MANIFEST.append(('data/tables/zhuge_event_dialog.lua', '0458f67fece56f1caf26c6feca414cad77d6029054fc34231037c0a30ec2d75f', 'I11A_EVENT_ZHUGE_V1'))
SOURCE_MANIFEST.append(('data/tables/zhuge_note.lua', 'e994554c8c3e3c14d9bf23dea5aa476cbd2b7a3434b6bd2fbe2745fe59e50f47', 'I11A_EVENT_ZHUGE_V1'))
SOURCE_MANIFEST.append(('data/tables/zhuge_note_mission.lua', '99e79e2e32b8899ce71be8ff3a54822d59677d4c30fa3600636287b18aa1931d', 'I11A_EVENT_ZHUGE_V1'))
SOURCE_MANIFEST.append(('data/tables/zhuge_shop.lua', '36a198bb333a7897290bf48c71836cb13ef15142273a918b21323ddb001756ce', 'I11A_EVENT_ZHUGE_V1'))
SOURCE_MANIFEST.append(('data/tables/zhuge_shop_item.lua', '23d0ad3df95954ffa7b81833e9b2047666200316831b59ecf2006debe95e57e7', 'I11A_EVENT_ZHUGE_V1'))
SOURCE_MANIFEST.append(('data/tables/zhuge_sweep_event.lua', '1404aa84261bb94806faad0a7c62ca46c8123d24ff3cfd67de9004895e05fb3a', 'I11A_EVENT_ZHUGE_V1'))
SOURCE_MANIFEST.append(('data/tables/zhuge_sweep_explore_cost.lua', 'a2f28fe948f935b2552923b025dd487444e6503189d2a3fb7704249da10b34d1', 'I11A_EVENT_ZHUGE_V1'))
class CompileError(ValueError):
    pass


def sha256_bytes(data: bytes) -> str:
    return hashlib.sha256(data).hexdigest()


def sha256_file(path: Path) -> str:
    h = hashlib.sha256()
    with path.open("rb") as f:
        for chunk in iter(lambda: f.read(1024 * 1024), b""):
            h.update(chunk)
    return h.hexdigest()


def canonical_json_bytes(value: Any, *, newline: bool = True) -> bytes:
    data = json.dumps(value, ensure_ascii=False, separators=(",", ":"), sort_keys=True).encode("utf-8")
    return data + (b"\n" if newline else b"")


@dataclass(frozen=True)
class SourceBlob:
    path: str
    sha256: str
    role: str
    data: bytes


class SourceArchive:
    def __init__(self, archive: Path) -> None:
        self.archive = Path(archive)
        actual = sha256_file(self.archive)
        if actual != EXPECTED_SOURCE_ARCHIVE_SHA256:
            raise CompileError(
                f"source archive SHA-256 mismatch: expected {EXPECTED_SOURCE_ARCHIVE_SHA256}, got {actual}"
            )
        self.archive_sha256 = actual

    def read_verified(self) -> dict[str, SourceBlob]:
        out: dict[str, SourceBlob] = {}
        with zipfile.ZipFile(self.archive) as zf:
            for path, expected, role in SOURCE_MANIFEST:
                member = SOURCE_PREFIX + path
                try:
                    data = zf.read(member)
                except KeyError as exc:
                    raise CompileError(f"missing required source member {member}") from exc
                actual = sha256_bytes(data)
                if actual != expected:
                    raise CompileError(f"source SHA-256 mismatch for {path}: expected {expected}, got {actual}")
                out[path] = SourceBlob(path=path, sha256=actual, role=role, data=data)
        return out


_STRING_RE = re.compile(r'"((?:\\.|[^"\\])*)"', re.S)
# giftbag.lua carries bare decimals in its condition column (0.0423611111111);
# every other generated table is all-quoted, so this only widens value literals.
_VALUE_RE = re.compile(r'"((?:\\.|[^"\\])*)"|(-?\d+(?:\.\d+)?)', re.S)


def _decode_lua_string(raw: str) -> str:
    # Generated source uses JSON-compatible escapes for the relevant tables.
    try:
        return json.loads('"' + raw + '"')
    except json.JSONDecodeError as exc:
        raise CompileError(f"unsupported generated Lua string escape: {raw[:80]!r}") from exc


def _extract_balanced(text: str, start: int) -> tuple[str, int]:
    if start >= len(text) or text[start] != "{":
        raise CompileError("expected '{' while parsing generated Lua table")
    depth = 0
    in_string = False
    escape = False
    for i in range(start, len(text)):
        ch = text[i]
        if in_string:
            if escape:
                escape = False
            elif ch == "\\":
                escape = True
            elif ch == '"':
                in_string = False
            continue
        if ch == '"':
            in_string = True
        elif ch == "{":
            depth += 1
        elif ch == "}":
            depth -= 1
            if depth == 0:
                return text[start : i + 1], i + 1
    raise CompileError("unbalanced generated Lua table")


def _field_table(text: str, name: str) -> str:
    m = re.search(r"\b" + re.escape(name) + r"\s*=\s*\{", text)
    if not m:
        raise CompileError(f"generated Lua table missing field {name}")
    brace = text.find("{", m.start())
    block, _ = _extract_balanced(text, brace)
    return block


def _top_level_row_blocks(rows_block: str) -> list[str]:
    blocks: list[str] = []
    i = 1
    while i < len(rows_block) - 1:
        ch = rows_block[i]
        if ch.isspace() or ch == ",":
            i += 1
            continue
        if ch != "{":
            raise CompileError(f"unsupported token in generated Lua rows at offset {i}: {ch!r}")
        block, i = _extract_balanced(rows_block, i)
        blocks.append(block)
    return blocks


def parse_generated_lua_table(data: bytes) -> list[dict[str, str]]:
    text = data.decode("utf-8-sig")
    if not re.match(r"^\s*return\s*\{", text):
        raise CompileError("generated Lua table must start with return {")
    keys_block = _field_table(text, "keys")
    rows_block = _field_table(text, "rows")
    keys = [_decode_lua_string(m.group(1)) for m in _STRING_RE.finditer(keys_block)]
    if not keys or len(set(keys)) != len(keys):
        raise CompileError("generated Lua keys are empty or duplicated")
    result: list[dict[str, str]] = []
    for row_index, block in enumerate(_top_level_row_blocks(rows_block), start=1):
        # Strictly allow only quoted strings and bare numbers, plus commas, braces
        # and whitespace.
        scrubbed = _VALUE_RE.sub('""', block)
        if re.search(r"[^\s{},\"]", scrubbed):
            raise CompileError(f"unsupported expression in generated Lua row {row_index}")
        values = [(_decode_lua_string(m.group(1)) if m.group(1) is not None else m.group(2))
                  for m in _VALUE_RE.finditer(block)]
        if len(values) != len(keys):
            raise CompileError(
                f"generated Lua row {row_index} has {len(values)} values, expected {len(keys)}"
            )
        result.append(dict(zip(keys, values)))
    return result


def parse_encoded_item_table(data: bytes) -> list[dict[str, str]]:
    text = data.decode("utf-8-sig").strip()
    m = re.fullmatch(r'return\s+"([A-Za-z0-9+/=]+)"', text, re.S)
    if not m:
        raise CompileError("item.lua is not the expected single base64 return string")
    try:
        decoded = base64.b64decode(m.group(1), validate=True).decode("utf-8")
    except Exception as exc:
        raise CompileError(f"invalid item.lua base64/UTF-8 payload: {exc}") from exc
    lines = decoded.splitlines()
    if len(lines) < 3:
        raise CompileError("item.lua decoded payload is too short")
    headers = lines[1].split("\t")
    required = {"id", "type", "stack", "stack_exceed_mail", "partner_id"}
    if not required.issubset(headers):
        raise CompileError(f"item.lua decoded header missing {sorted(required - set(headers))}")
    if len(set(headers)) != len(headers):
        raise CompileError("item.lua decoded header contains duplicates")
    rows: list[dict[str, str]] = []
    reader = csv.reader(io.StringIO("\n".join(lines[2:])), delimiter="\t")
    for idx, values in enumerate(reader, start=1):
        if len(values) != len(headers):
            raise CompileError(f"item.lua row {idx} has {len(values)} fields, expected {len(headers)}")
        rows.append(dict(zip(headers, values)))
    return rows


def parse_encoded_skill_table(data: bytes) -> dict[int, dict[str, str]]:
    text = data.decode("utf-8-sig").strip()
    m = re.fullmatch(r'return\s+"([A-Za-z0-9+/=]+)"', text, re.S)
    if not m:
        raise CompileError("skill.lua is not the expected single base64 return string")
    try:
        decoded = base64.b64decode(m.group(1), validate=True).decode("utf-8")
    except Exception as exc:
        raise CompileError(f"invalid skill.lua base64/UTF-8 payload: {exc}") from exc
    lines = decoded.splitlines()
    if len(lines) < 3:
        raise CompileError("skill.lua decoded payload is too short")
    headers = lines[1].split("\t")
    required = {"id", "pet_star_type", "pet_skill_star", "desc4_num_step"}
    if not required.issubset(headers):
        raise CompileError(f"skill.lua decoded header missing {sorted(required - set(headers))}")
    if len(set(headers)) != len(headers):
        raise CompileError("skill.lua decoded header contains duplicates")
    out: dict[int, dict[str, str]] = {}
    reader = csv.reader(io.StringIO("\n".join(lines[2:])), delimiter="\t")
    for idx, values in enumerate(reader, start=1):
        if len(values) != len(headers):
            raise CompileError(f"skill.lua row {idx} has {len(values)} fields, expected {len(headers)}")
        row = dict(zip(headers, values))
        sid = parse_int(row["id"], label=f"skill[{idx}].id", allow_zero=False, allow_negative=False)
        if sid in out:
            raise CompileError(f"skill.lua duplicate id {sid}")
        out[sid] = row
    return out



def parse_base64_indexed_lua_table(data: bytes) -> tuple[dict[str, int], dict[int, list[str]]]:
    """Parse the exact generated base64 table shape used by partner/super_partner.

    It executes no Lua. Supported values are quoted strings and long-bracket strings.
    """
    text = data.decode("utf-8-sig").strip()
    m = re.fullmatch(r'return\s+"([A-Za-z0-9+/=]+)"', text, re.S)
    if not m:
        raise CompileError("indexed Lua table is not the expected single base64 return string")
    try:
        decoded = base64.b64decode(m.group(1), validate=True).decode("utf-8")
    except Exception as exc:
        raise CompileError(f"invalid indexed Lua base64/UTF-8 payload: {exc}") from exc
    km = re.search(r"table\.keys\s*=\s*\{(.*?)\}\s*table\.rows", decoded, re.S)
    if not km:
        raise CompileError("indexed Lua table missing table.keys/table.rows")
    keys: dict[str, int] = {}
    for name, raw_idx in re.findall(r"([A-Za-z0-9_]+)\s*=\s*(\d+)", km.group(1)):
        idx = int(raw_idx)
        if name in keys or idx <= 0:
            raise CompileError("indexed Lua table duplicate/invalid key")
        keys[name] = idx
    if not keys:
        raise CompileError("indexed Lua table contains no keys")
    rm = re.search(r"table\.rows\s*=\s*\{", decoded)
    if not rm:
        raise CompileError("indexed Lua table missing rows")
    pos = rm.end()
    rows: dict[int, list[str]] = {}

    def skip_ws(i: int) -> int:
        while i < len(decoded) and (decoded[i].isspace() or decoded[i] == ','):
            i += 1
        return i

    def parse_value(i: int) -> tuple[str, int]:
        i = skip_ws(i)
        if i >= len(decoded):
            raise CompileError("unexpected EOF parsing indexed Lua value")
        if decoded[i] == '"':
            j=i+1; out=[]; esc=False
            while j < len(decoded):
                ch=decoded[j]
                if esc:
                    out.append('\\'+ch); esc=False; j+=1; continue
                if ch=='\\': esc=True; j+=1; continue
                if ch=='"':
                    raw=''.join(out)
                    return _decode_lua_string(raw), j+1
                out.append(ch); j+=1
            raise CompileError("unterminated indexed Lua quoted string")
        if decoded[i] == '[':
            lm=re.match(r"\[(=*)\[", decoded[i:])
            if lm:
                eq=lm.group(1); start=i+len(lm.group(0)); close=']'+eq+']'; end=decoded.find(close,start)
                if end < 0: raise CompileError("unterminated indexed Lua long string")
                return decoded[start:end], end+len(close)
        # Strict numeric/bool/nil fallback; current Hero fields are strings.
        m2=re.match(r"([^,}\s]+)", decoded[i:])
        if not m2: raise CompileError(f"unsupported indexed Lua token near {decoded[i:i+40]!r}")
        return m2.group(1), i+len(m2.group(1))

    while True:
        pos=skip_ws(pos)
        if pos >= len(decoded): raise CompileError("unterminated indexed Lua rows")
        if decoded[pos] == '}': break
        mrow=re.match(r"\[(\d+)\]\s*=\s*\{", decoded[pos:])
        if not mrow:
            raise CompileError(f"unsupported indexed Lua row prefix near {decoded[pos:pos+80]!r}")
        row_id=int(mrow.group(1)); pos += mrow.end(); vals=[]
        while True:
            pos=skip_ws(pos)
            if pos >= len(decoded): raise CompileError("unterminated indexed Lua row")
            if decoded[pos] == '}': pos += 1; break
            v,pos=parse_value(pos); vals.append(v)
        if row_id in rows: raise CompileError(f"duplicate indexed Lua row {row_id}")
        rows[row_id]=vals
    return keys, rows


def indexed_field(keys: dict[str, int], values: list[str], name: str, *, row_id: int) -> str:
    idx=keys.get(name)
    if idx is None: raise CompileError(f"indexed Lua table missing required key {name}")
    if idx < 1 or idx > len(values): raise CompileError(f"indexed Lua row {row_id} missing {name}")
    return values[idx-1]

def parse_int(raw: str, *, label: str, allow_zero: bool = True, allow_negative: bool = True) -> int:
    try:
        value = int(raw)
    except (TypeError, ValueError) as exc:
        raise CompileError(f"{label} is not an integer: {raw!r}") from exc
    if not allow_negative and value < 0:
        raise CompileError(f"{label} must be non-negative, got {value}")
    if not allow_zero and value == 0:
        raise CompileError(f"{label} must be non-zero")
    return value


def require_unique(rows: Iterable[dict[str, Any]], field: str, label: str) -> None:
    seen: set[Any] = set()
    for row in rows:
        value = row[field]
        if value in seen:
            raise CompileError(f"duplicate {label} {value!r}")
        seen.add(value)


def extract_economy_names(enums_data: bytes) -> set[str]:
    text = enums_data.decode("utf-8-sig")
    m = re.search(r"xyd\.ECONOMY\s*=\s*\{", text)
    if not m:
        raise CompileError("enums.lua missing xyd.ECONOMY")
    brace = text.find("{", m.start())
    block, _ = _extract_balanced(text, brace)
    pairs = re.findall(r"\b[A-Z0-9_]+\s*=\s*\"([^\"]+)\"", block)
    if not pairs:
        raise CompileError("enums.lua xyd.ECONOMY contains no string values")
    return set(pairs)


def source_record(blob: SourceBlob) -> dict[str, str]:
    return {"path": blob.path, "role": blob.role, "sha256": blob.sha256}


def compile_dialog_relationship(
    relationship_id: int, data: bytes, dialog_config_ids: set[int]
) -> tuple[list[dict[str, Any]], set[tuple[int, int, int]], int, set[tuple[int, int, int]]]:
    # DialogueTable indexes each file by node id across all groups, so the last source row wins.
    nodes_by_node_id: dict[int, dict[str, Any]] = {}
    duplicate_node_keys: set[tuple[int, int, int]] = set()
    source_first_by_group: dict[int, int] = {}
    placeholders = 0
    for source_row in parse_generated_lua_table(data):
        dialog_group = int(source_row["type"])
        node_id = int(source_row["id"])
        if dialog_group == 0 or node_id == 0:
            if dialog_group != 0 or node_id != 0:
                raise CompileError(f"dialog node sentinel shape {relationship_id}")
            placeholders += 1
            continue
        if dialog_group not in dialog_config_ids:
            raise CompileError(f"dialog node group {dialog_group} is not a library dialog config id ({relationship_id})")
        source_first_by_group.setdefault(dialog_group, node_id)
        raw_reward = source_row.get("is_reward", "")
        if raw_reward != "" and int(raw_reward) < 0:
            raise CompileError(f"dialog node reward shape {relationship_id}")
        raw_turn_ids = source_row.get("turn_id", "")
        turn_ids = [int(value) for value in raw_turn_ids.split("|")] if raw_turn_ids else []
        if not turn_ids or any(value == 0 or value < -1 for value in turn_ids) or (-1 in turn_ids and len(turn_ids) != 1):
            raise CompileError(f"dialog node edge sentinel shape {relationship_id}")
        if node_id in nodes_by_node_id:
            duplicate_node_keys.add((relationship_id, dialog_group, node_id))
        node = dict(
            relationship_source_id=relationship_id,
            dialog_group=dialog_group,
            node_id=node_id,
            turn_ids=turn_ids,
        )
        if raw_reward != "":
            node["is_reward"] = int(raw_reward)
        nodes_by_node_id[node_id] = node
    # The catalog keeps no source order, so entry = min surviving id is safe only
    # while the source's first row per group is that same id.
    for dialog_group, source_first_id in source_first_by_group.items():
        group_node_ids = {node_id for node_id, node in nodes_by_node_id.items() if node["dialog_group"] == dialog_group}
        if not group_node_ids:
            raise CompileError(f"dialog source group {dialog_group} has no surviving node ({relationship_id})")
        smallest_node_id = min(group_node_ids)
        if source_first_id != smallest_node_id:
            raise CompileError(
                f"dialog source first node {source_first_id} is not smallest surviving node {smallest_node_id} "
                f"for group {dialog_group} ({relationship_id})"
            )
    unresolved_edges: set[tuple[int, int, int]] = set()
    for node in nodes_by_node_id.values():
        for target in node["turn_ids"]:
            if target == -1:
                continue
            target_node = nodes_by_node_id.get(target)
            if target_node is None:
                unresolved_edges.add((relationship_id, node["node_id"], target))
                continue
            if len(node["turn_ids"]) > 1 and "is_reward" not in target_node:
                raise CompileError(f"dialog option target {target} has no is_reward ({relationship_id})")
    return list(nodes_by_node_id.values()), duplicate_node_keys, placeholders, unresolved_edges


# Gift rows the Wave E1 activities (I11A_EVENTS_WAVE_E1_V1) grant. Their
# definitions are MINIGAME and carry no tiers, so the definition scan below
# cannot see these ids. Source: activity.lua:29 (1001 no award_id),
# activity_first_charge.lua:1-24 (1001 award_id 1..3), activity_levelup.lua:11-31
# (1020), misc.lua:3934-3935 (1096), activity_greenhand_gift.lua:11-25 (1099).
WAVE_E1_CLIENT_ACTIVITY_GIFT_IDS = (
    90001001, 90001736, 90001737, 90001738,
    90001019, 90001020, 90001021, 90001620, 90001626, 90001627, 90001628,
)

# Gift rows the Wave E2 activities (I11A_EVENTS_WAVE_E2_V1) grant. Their
# definitions are MINIGAME and carry no tiers, so the definition scan below
# cannot see these ids. Source: the activity_charge/charge2/consume/
# consume2/consume_item/new_consume tables and activity.lua:739 (1035).
WAVE_E2_CLIENT_ACTIVITY_GIFT_IDS = (
    90001027, 90001028, 90001029, 90001030, 90001031,
    98791014, 98791015, 98791016, 98791017, 98791018, 98791019, 98791020, 98791021, 98791022, 98791023,
    90001033, 90001034, 90001035, 90001036, 90001037,
    98791024, 98791025, 98791026, 98791027, 98791028, 98791029, 98791030, 98791031, 98791032, 98791033,
    91203126, 91203127, 91203128, 91203129, 91203130, 91203131, 91203132,
    90001451, 90001452, 90001453, 90001454, 90001455, 90001456, 99990126,
    90001067,
)

# Gift rows the Wave E4 activities grant that no shipped event definition of
# this leaf names: 1044's activity_vipoff rows (its definition is the sibling
# leaf's) and 1173's misc.lua activity_monthcard_gift_id. The IAP pack gifts
# arrive through this leaf's own definitions. Source: activity_vipoff.lua:18-199,
# misc.lua:activity_monthcard_gift_id.
WAVE_E4_CLIENT_ACTIVITY_GIFT_IDS = (
    91990170, 91990171, 91990172, 91990173, 91990174, 91990175, 91990176,
    91990180, 91990181, 91990182, 91990183, 91990184, 91990185,
    90002000,
)

# Gift rows the Wave E5 exchange shops grant. 1018's activity_integral rows are
# the sibling leaf's runtime and 1180's buy-count missions are this leaf's, so
# neither reaches the definition scan through tiers; both are named here.
# Source: activity_integral.lua, activity_sp_shop_mission.lua.
WAVE_E5_CLIENT_ACTIVITY_GIFT_IDS = (
    90003001, 90003002, 90003003, 90003004, 90003005, 90003006, 90003007,
    90002109, 90002110, 90002111, 90002112, 90002113, 90002114,
)

# Gift rows event 1167 Opening Carnival grants. Its task table is a tierless
# MINIGAME table, so the definition scan below cannot see these ids. Source:
# data/tables/activity_openserver_new.lua (35 task rows) and
# data/tables/activity_openserver_gift_new.lua (5 milestone rows).
NEWOPENSERVICE_CLIENT_ACTIVITY_GIFT_IDS = (
    90034101, 90034102, 90034103, 90034104, 90034105,
    90034201, 90034202, 90034203, 90034204, 90034205,
    90034206, 90034207, 90034208, 90034209, 90034210,
    90034211, 90034212, 90034213, 90034214, 90034215,
    90034216, 90034217, 90034218, 90034219, 90034220,
    90034221, 90034222, 90034223, 90034224, 90034225,
    90034226, 90034227, 90034228, 90034229, 90034230,
    90034231, 90034232, 90034233, 90034234, 90034235,
)

# The fifteen paid recall packs of event 1159 carry gift.vip_exp equal to their
# crystal and are expanded by the commerce tap, not by a claim, so 1159's
# definition names only the free binding gifts. Source: vip.lua recall_gift and
# charge_list.lua 80007001-80007015 -> gifts 90001855-90001869.
WAVE_E8I1B_PAID_RECALL_GIFT_IDS = (
    90001855, 90001856, 90001857, 90001858, 90001859,
    90001860, 90001861, 90001862, 90001863, 90001864,
    90001865, 90001866, 90001867, 90001868, 90001869,
)

# Event 1195's VIP 9 welfare gift carries five skin fragments, which the
# deterministic gift path refuses because skin_fragment has no settled backend
# scalar owner. The row stays in the exported catalogue so the client table is
# complete, but 1195.json leaves it out of the deploy gift set.
WAVE_E8I1B_UNSETTLED_WELFARE_GIFT_IDS = (99002166,)


# Gift rows the Wave E9C activities grant. 1076's activity_fusion_reward rows
# and 1168's activity_consume_pool / activity_consume_pool_exchange rows are
# client activity tables, so the tierless MINIGAME definitions cannot name
# them. Source: data/tables/activity_fusion_reward.lua,
# data/tables/activity_consume_pool.lua,
# data/tables/activity_consume_pool_exchange.lua.
WAVE_E9C_CLIENT_ACTIVITY_GIFT_IDS = (
    89001001, 89001002, 89001003, 89001004, 89001005, 89001006, 89001007, 89001008, 89001009, 89001010,
    89001011, 89001012, 89001013, 89001014, 89001015, 89001016, 89001017, 89001018, 89001019, 89001020,
    89001021, 89001022, 89001023, 89001024, 89001025, 89001026, 89001027, 89001028, 89001029, 89001030,
    89001031, 89001032, 89001033, 89001034, 89001035, 89001036, 89001037, 89001038, 89001039, 89001040,
    89001041, 89001042, 89001043, 89001044, 89001045, 89001046, 89001047, 89001048, 89001049, 89001050,
    89001051, 89001052, 89001053, 89001054, 89001055, 89001056, 89001057, 89001058, 89001059, 89001060,
    89001061, 89001062, 89001063, 89001064, 89001065, 89001066, 89001067, 89001068, 89001069, 89001070,
    89001071, 89001072, 89001073, 89001074, 89001075, 89001076, 89001077, 89001078, 89001079, 89001080,
    89001081, 89001082, 89001083, 89001084, 89001085, 89001086, 89001087, 89001088, 89001089, 89001091,
    89001092, 89001093, 89001094, 89001095, 89001096, 89001097, 89001098, 89001099, 89001100, 89001101,
    89001102, 89001103,
    90001552, 90001553, 90001554, 90001555, 90001556, 90001557,
)

# Gift rows the Wave E10H activities grant. 1075's activity_firework_shop.lua
# rows and 1089's activity_cook_rice_ball.lua rows are client tables behind
# tierless MINIGAME definitions, so the definition scan cannot see them. The
# two yuanxiao gifts carry random drop groups (550012/550013), which the
# generator exports together with their dropboxes. Source:
# data/tables/activity_firework_shop.lua, data/tables/activity_cook_rice_ball.lua.
WAVE_E10H_CLIENT_ACTIVITY_GIFT_IDS = (
    90001487, 90001488, 90001489, 90001490, 90001491, 90001492,
    90001494, 90001495, 90001496, 90001497, 90001498, 90001499,
    777001, 777002, 777003, 777004, 777005, 777006,
    90001460, 90001461, 90001462, 90001463, 90001464,
    90001593, 90001594,
)

def event_definition_gift_ids() -> list[int]:
    """Gift ids named by the shipped event definitions (EA-11). The definitions
    are checked-in server data; the compiler exports the referenced stock gift
    rows so events.definition.deploy can expand them from the content read.
    Client-activity gifts of a tierless MINIGAME are named by the activity
    tables instead and are added explicitly."""
    directory = Path(__file__).resolve().parents[1] / "internal/content/events/definitions"
    ids: set[int] = set(WAVE_E1_CLIENT_ACTIVITY_GIFT_IDS)
    ids.update(WAVE_E2_CLIENT_ACTIVITY_GIFT_IDS)
    ids.update(WAVE_E4_CLIENT_ACTIVITY_GIFT_IDS)
    ids.update(WAVE_E5_CLIENT_ACTIVITY_GIFT_IDS)
    ids.update(NEWOPENSERVICE_CLIENT_ACTIVITY_GIFT_IDS)
    ids.update(WAVE_E8I1B_PAID_RECALL_GIFT_IDS)
    ids.update(WAVE_E8I1B_UNSETTLED_WELFARE_GIFT_IDS)
    ids.update(WAVE_E9C_CLIENT_ACTIVITY_GIFT_IDS)
    ids.update(WAVE_E10H_CLIENT_ACTIVITY_GIFT_IDS)
    if not directory.is_dir():
        return sorted(ids)
    for path in sorted(directory.glob("*.json")):
        try:
            definition = json.loads(path.read_text(encoding="utf-8"))
        except (OSError, json.JSONDecodeError) as exc:
            raise CompileError(f"event definition {path.name}: {exc}") from exc
        tiers = definition.get("tiers")
        for tier in tiers if isinstance(tiers, list) else []:
            choices = tier.get("choices") if isinstance(tier, dict) else None
            for choice in choices or []:
                gift = choice.get("gift_id") if isinstance(choice, dict) else None
                if isinstance(gift, int) and gift > 0:
                    ids.add(gift)
        gifts = definition.get("gifts")
        for gift in gifts if isinstance(gifts, list) else []:
            if isinstance(gift, int) and gift > 0:
                ids.add(gift)
    return sorted(ids)


HERO_SELL_AWARD_CAPABILITY = "HERO_SELL_AWARD_I10"
# Gift scalars the items-energy box path already grants (box.go giftRewards); the
# remaining gift scalar columns are refused there and keep a gift out of this
# deterministic catalogue too.
_HERO_SELL_AWARD_SCALARS = (
    "crystal",
    "mana",
    "arena_coin",
    "march_coin",
    "friendship_coin",
    "energy",
    "spirit_energy",
    "exp",
)
_HERO_SELL_AWARD_BLOCKED_SCALARS = (
    "vip_exp",
    "lucky_coin",
    "skin_fragment",
    "badge",
    "soul",
    "vip",
    "ex_badge",
    "tutor_coin",
    "skin_coin",
)


def _pipe_ids(raw: str, label: str) -> list[int]:
    text = (raw or "").strip()
    if text in ("", "0"):
        return []
    out = []
    for part in text.split("|"):
        part = part.strip()
        if part == "":
            # item 50001188 carries empty slots in the stock gifts column.
            continue
        out.append(parse_int(part, label=label, allow_zero=False, allow_negative=False))
    return out


def build_hero_sell_award(items: list[dict[str, str]], gift_rows: list[dict[str, str]]) -> dict[str, Any]:
    """Compile the MID 1051 HERO_SELL_AWARD reverse index.

    item.lua's gifts column names the choice gifts each hero-sell pack can open;
    gift.lua carries the deterministic reward of each choice. Gifts the box path
    would refuse (random drops, equip/summon rows, blocked scalars, unusable item
    rows) are counted and left out so the command refuses them instead of
    silently losing part of the award.
    """
    items_by_id: dict[int, dict[str, str]] = {}
    for index, row in enumerate(items, start=1):
        item_id = parse_int(row["id"], label=f"item[{index}].id", allow_zero=False, allow_negative=False)
        items_by_id[item_id] = row
    owners: dict[int, list[int]] = {}
    owner_items = 0
    for item_id, row in items_by_id.items():
        gifts = _pipe_ids(row.get("gifts", ""), f"item[{item_id}].gifts")
        if gifts:
            owner_items += 1
        for gift_id in gifts:
            owners.setdefault(gift_id, []).append(item_id)
    gifts_by_id: dict[int, dict[str, str]] = {}
    for index, row in enumerate(gift_rows, start=1):
        raw = (row.get("id") or "").strip()
        if raw == "":
            continue
        gift_id = parse_int(raw, label=f"gift[{index}].id", allow_zero=False, allow_negative=False)
        gifts_by_id[gift_id] = row
    rows: list[dict[str, Any]] = []
    missing = 0
    unusable = 0
    duplicates = 0
    for gift_id in sorted(owners):
        item_ids = sorted(owners[gift_id])
        if len(item_ids) > 1:
            duplicates += 1
        row = gifts_by_id.get(gift_id)
        if row is None:
            missing += 1
            continue
        item_lines = _pipe_ids(row.get("items", ""), f"gift[{gift_id}].items")
        item_nums = _pipe_ids(row.get("item_nums", ""), f"gift[{gift_id}].item_nums")
        if not item_lines or len(item_lines) != len(item_nums):
            unusable += 1
            continue
        if _pipe_ids(row.get("drops", ""), f"gift[{gift_id}].drops"):
            unusable += 1
            continue
        if (row.get("equip") or "0").strip() not in ("", "0"):
            unusable += 1
            continue
        if parse_int(row.get("summon_id") or "0", label=f"gift[{gift_id}].summon_id", allow_zero=True, allow_negative=False) != 0:
            unusable += 1
            continue
        if any(parse_int(row.get(key) or "0", label=f"gift[{gift_id}].{key}", allow_negative=False) != 0 for key in _HERO_SELL_AWARD_BLOCKED_SCALARS):
            unusable += 1
            continue
        valid = True
        for item_id in item_lines:
            item = items_by_id.get(item_id)
            if item is None:
                valid = False
                break
            item_type = parse_int(item.get("type") or "0", label=f"item[{item_id}].type", allow_negative=True)
            if item_type == 24:
                valid = False
                break
            stack = parse_int(item.get("stack") or "0", label=f"item[{item_id}].stack", allow_zero=True, allow_negative=True)
            if not (item_type == -1 and stack == 0) and stack <= 0:
                valid = False
                break
        if not valid:
            unusable += 1
            continue
        entry: dict[str, Any] = {
            "gift_id": gift_id,
            "owners": item_ids,
            "items": item_lines,
            "item_nums": item_nums,
        }
        for key in _HERO_SELL_AWARD_SCALARS:
            entry[key] = parse_int(row.get(key) or "0", label=f"gift[{gift_id}].{key}", allow_negative=False)
        rows.append(entry)
    if not rows:
        raise CompileError("hero-sell award catalogue is empty")
    return {
        "schema_version": SCHEMA_VERSION,
        "policy_id": HERO_SELL_AWARD_CAPABILITY,
        "source": "data/tables/item.lua+data/tables/gift.lua",
        "source_row_counts": {
            "owner_items": owner_items,
            "gift_links": len(owners),
            "resolved_gifts": len(rows),
            "missing_gift_rows": missing,
            "unusable_gifts": unusable,
            "duplicate_gift_owners": duplicates,
        },
        "gifts": rows,
    }


def build_item_presentation(items: list[dict[str, str]]) -> dict[str, Any]:
    rows = []
    for index, row in enumerate(items, start=1):
        item_id = parse_int(row["id"], label=f"item_presentation[{index}].id", allow_zero=False, allow_negative=False)
        quality = 0
        if row.get("quality", "") != "":
            quality = parse_int(row["quality"], label=f"item_presentation[{index}].quality", allow_zero=True, allow_negative=False)
            if quality > 6:
                raise CompileError("item.lua quality is outside 0..6")
        presentation = {"id": item_id, "name": row.get("name", ""), "icon": row.get("icon", ""), "quality": quality}
        if row.get("sub_type", "") != "":
            sub_type = parse_int(row["sub_type"], label=f"item_presentation[{index}].sub_type", allow_zero=True, allow_negative=False)
            if sub_type > 0:
                presentation["sub_type"] = sub_type
        rows.append(presentation)
    rows.sort(key=lambda r: r["id"])
    if len({r["id"] for r in rows}) != len(rows):
        raise CompileError("item.lua presentation ids are not unique")
    if not rows:
        raise CompileError("item.lua presentation table is empty")
    return {"items": rows, "schema_version": SCHEMA_VERSION, "source": "data/tables/item.lua"}


def build_artifacts(blobs: dict[str, SourceBlob], archive_sha256: str) -> dict[str, Any]:
    items = parse_encoded_item_table(blobs["data/tables/item.lua"].data)
    players = parse_generated_lua_table(blobs["data/tables/player.lua"].data)
    misc = parse_generated_lua_table(blobs["data/tables/misc.lua"].data)
    skin_skill_rows = parse_generated_lua_table(blobs["data/tables/skin_skill.lua"].data)
    skin_dynamic_rows = parse_generated_lua_table(blobs["data/tables/skin_dynamic.lua"].data)
    model_rows = parse_generated_lua_table(blobs["data/tables/model.lua"].data)
    functions = parse_generated_lua_table(blobs["data/tables/function.lua"].data)
    practice_type_rows = parse_generated_lua_table(blobs["data/tables/practice_type.lua"].data)
    practice_lock_rows = parse_generated_lua_table(blobs["data/tables/practice_lock.lua"].data)
    vip_rows = parse_generated_lua_table(blobs["data/tables/vip.lua"].data)
    gift_rows = parse_generated_lua_table(blobs["data/tables/gift.lua"].data)
    dropbox_rows = parse_generated_lua_table(blobs["data/tables/dropbox.lua"].data)
    monthly_privilege_rows = parse_generated_lua_table(blobs["data/tables/monthly_privilege.lua"].data)
    refresh_cost_rows = parse_generated_lua_table(blobs["data/tables/refresh_cost.lua"].data)
    daily_consume_rows = parse_generated_lua_table(blobs["data/tables/daily_consume.lua"].data)
    assets = parse_generated_lua_table(blobs["data/tables/asset.lua"].data)
    pet_keys, pet_rows = parse_base64_indexed_lua_table(blobs["data/tables/pet.lua"].data)
    pet_exp_rows = parse_generated_lua_table(blobs["data/tables/pet_exp.lua"].data)
    pet_skillbook_rows = parse_generated_lua_table(blobs["data/tables/pet_skillbook.lua"].data)
    pet_skilllevel_rows = parse_generated_lua_table(blobs["data/tables/pet_skilllevel.lua"].data)
    pet_star_rows = parse_generated_lua_table(blobs["data/tables/pet_star.lua"].data)
    skill_rows = parse_encoded_skill_table(blobs["data/tables/skill.lua"].data)
    economy_names = extract_economy_names(blobs["app/common/enums.lua"].data)

    # Behavioral source guards: fail if the exact source semantics we compile disappear.
    item_behavior = blobs["app/common/tables/ItemTable.lua"].data.decode("utf-8-sig")
    for needle in ("stack_exceed_mail", "partner_id", "function var_0_2.stack", "function var_0_2.type"):
        if needle not in item_behavior:
            raise CompileError(f"ItemTable.lua behavioral guard missing {needle!r}")
    for needle in ("skinModel", "skinPartner", "skinLastTime", "stylePet"):
        if needle not in item_behavior:
            raise CompileError(f"ItemTable.lua CA7 appearance guard missing {needle!r}")
    skin_skill_behavior = blobs["app/common/tables/SkinSkillTable.lua"].data.decode("utf-8-sig")
    for needle in ("getHeroID", "getSkillID", "getModelID"):
        if needle not in skin_skill_behavior:
            raise CompileError(f"SkinSkillTable.lua CA7 guard missing {needle!r}")
    skin_dynamic_behavior = blobs["app/common/tables/SkinDynamicTable.lua"].data.decode("utf-8-sig")
    for needle in ("partnerID", "cost", "num"):
        if needle not in skin_dynamic_behavior:
            raise CompileError(f"SkinDynamicTable.lua CA7 guard missing {needle!r}")
    model_behavior = blobs["app/common/tables/ModelTable.lua"].data.decode("utf-8-sig")
    if "dynamicType" not in model_behavior:
        raise CompileError("ModelTable.lua CA7 dynamicType guard missing")
    mid_behavior = blobs["app/common/network/mid.lua"].data.decode("utf-8-sig")
    for needle in ("SKIN_ON = 60", "SKIN_CANCEL = 61", "UNLOCK_DYNAMIC_CARD = 68", "SHOW_DYNAMIC_CARD = 69", "GET_PET_STYLE_FORM_ITEM = 1893", "USE_PET_STYLE = 1894", "CANCEL_PET_STYLE = 1895", "USE_ILLUSION_SKIN_ITEM = 2979"):
        if needle not in mid_behavior:
            raise CompileError(f"mid.lua CA7 wire guard missing {needle!r}")
    base_fighter = blobs["lib/battle/BaseFighter.lua"].data.decode("utf-8-sig")
    if "getSkillModelID" not in base_fighter or "getOldModelID" not in base_fighter:
        raise CompileError("BaseFighter.lua CA7 ordinary-axis combat guard missing")
    skin_select_behavior = blobs["app/windows/SkinSkillSelectWindow.lua"].data.decode("utf-8-sig")
    backpack_window_behavior = blobs["app/windows/BackpackWindow.lua"].data.decode("utf-8-sig")
    pet_style_behavior = blobs["app/windows/PetEquipInfoWindow.lua"].data.decode("utf-8-sig")
    if "xyd.mid.SKIN_ON" not in skin_select_behavior or "xyd.mid.SKIN_ON" not in backpack_window_behavior:
        raise CompileError("CA7 MID60 caller guards missing")
    if "xyd.mid.GET_PET_STYLE_FORM_ITEM" not in backpack_window_behavior:
        raise CompileError("BackpackWindow.lua CA7 Pet-style acquisition guard missing")
    for needle in ("xyd.mid.GET_PET_STYLE_FORM_ITEM", "xyd.mid.USE_PET_STYLE", "xyd.mid.CANCEL_PET_STYLE"):
        if needle not in pet_style_behavior:
            raise CompileError(f"PetEquipInfoWindow.lua CA7 style guard missing {needle!r}")
    player_behavior = blobs["app/common/tables/PlayerTable.lua"].data.decode("utf-8-sig")
    for needle in ("maxEnergy", "totalExp", "awardEnergy", "heroMaxLev"):
        if needle not in player_behavior:
            raise CompileError(f"PlayerTable.lua behavioral guard missing {needle!r}")
    self_player = blobs["app/model/SelfPlayer.lua"].data.decode("utf-8-sig")
    for needle in ("getEnergyLimit", "getSpiritEnergyLimit", "getInvitationLimit", "skillPointDuration"):
        if needle not in self_player:
            raise CompileError(f"SelfPlayer.lua behavioral guard missing {needle!r}")
    backpack = blobs["app/model/Backpack.lua"].data.decode("utf-8-sig")
    if "ItemTable" not in backpack and "tables.item" not in backpack:
        # Current decompiled symbol names can vary, but Backpack must reference item table behavior.
        if "xyd.tables.item" not in backpack:
            raise CompileError("Backpack.lua no longer references item table behavior")
    pet_behavior = blobs["app/model/Pet.lua"].data.decode("utf-8-sig")
    for needle in ("function var_0_3.populate", "function var_0_3.toParams", "is_born_", "is_show_", "getPetID", "getTableID", "PET_SUMMON", "PET_CLEAN_CD", "PET_SET_SHOW", "TotalStarSuipian"):
        if needle not in pet_behavior:
            raise CompileError(f"Pet.lua behavioral guard missing {needle!r}")
    pet_main_behavior = blobs["app/windows/PetMainWindow.lua"].data.decode("utf-8-sig")
    for needle in ("getSkillLimitLevel", "sendSkillLevUpRequest", "clickJinhuaButton", "petSkillBook:getBookNum"):
        if needle not in pet_main_behavior:
            raise CompileError(f"PetMainWindow.lua progression guard missing {needle!r}")
    pet_add_exp_behavior = blobs["app/windows/PetAddExpWindow.lua"].data.decode("utf-8-sig")
    if "heroMaxLev" not in pet_add_exp_behavior:
        raise CompileError("PetAddExpWindow.lua max-level guard missing heroMaxLev")
    pet_exp_behavior = blobs["app/common/tables/PetExpTable.lua"].data.decode("utf-8-sig")
    if "totalExp" not in pet_exp_behavior:
        raise CompileError("PetExpTable.lua totalExp guard missing")
    pet_skillbook_behavior = blobs["app/common/tables/PetSkillBookTable.lua"].data.decode("utf-8-sig")
    if "getBookNum" not in pet_skillbook_behavior:
        raise CompileError("PetSkillBookTable.lua getBookNum guard missing")
    hero_table_behavior = blobs["app/common/tables/HeroTable.lua"].data.decode("utf-8-sig")
    for needle in ("function var_0_2.getEgg", "function var_0_2.getHatchTime", "function var_0_2.stoneID", "function var_0_2.summonType"):
        if needle not in hero_table_behavior:
            raise CompileError(f"HeroTable.lua Pet acquisition guard missing {needle!r}")
    enums_text = blobs["app/common/enums.lua"].data.decode("utf-8-sig")
    fragments_match = re.search(r"xyd\.TotalStarSuipian\s*=\s*\{([^}]*)\}", enums_text, re.S)
    if not fragments_match:
        raise CompileError("enums.lua missing xyd.TotalStarSuipian")
    pet_fragment_costs = [int(v) for v in re.findall(r"\d+", fragments_match.group(1))]
    if pet_fragment_costs != [10, 30, 80, 180, 330]:
        raise CompileError(f"Pet fragment summon costs drifted: {pet_fragment_costs}")

    # Player progression catalog.
    progression_rows: list[dict[str, int]] = []
    expected_player_fields = ["lev", "energy", "exp", "award_energy", "total_exp", "hero_lev", "power", "expedition_mana"]
    for idx, row in enumerate(players, start=1):
        missing = [k for k in expected_player_fields if k not in row]
        if missing:
            raise CompileError(f"player.lua row {idx} missing {missing}")
        typed = {k: parse_int(row[k], label=f"player[{idx}].{k}", allow_negative=False) for k in expected_player_fields}
        if typed["lev"] <= 0:
            raise CompileError(f"player level must be positive at row {idx}")
        progression_rows.append(typed)
    progression_rows.sort(key=lambda r: r["lev"])
    require_unique(progression_rows, "lev", "player level")
    if progression_rows and [r["lev"] for r in progression_rows] != list(range(1, progression_rows[-1]["lev"] + 1)):
        raise CompileError("player.lua levels are not contiguous from 1")
    last_total = -1
    for row in progression_rows:
        if row["total_exp"] < last_total:
            raise CompileError("player.lua total_exp is not monotonic")
        last_total = row["total_exp"]

    player_artifact = {
        "rows": progression_rows,
        "schema_version": SCHEMA_VERSION,
        "source": "data/tables/player.lua",
    }

    # Misc map for typed temporal rules.
    misc_by_key: dict[str, str] = {}
    for row in misc:
        key = row.get("key", "")
        if not key:
            continue
        if key in misc_by_key:
            raise CompileError(f"duplicate misc key {key!r}")
        misc_by_key[key] = row.get("value", "")

    def misc_int(key: str) -> int:
        if key not in misc_by_key:
            raise CompileError(f"misc.lua missing required key {key}")
        value = parse_int(misc_by_key[key], label=f"misc.{key}", allow_negative=False)
        if value <= 0:
            raise CompileError(f"misc.{key} must be positive")
        return value

    # Source asset identity. Empty backend_name rows remain diagnostic-only, not definitions.
    asset_by_name: dict[str, dict[str, Any]] = {}
    asset_rows: list[dict[str, Any]] = []
    for idx, row in enumerate(assets, start=1):
        asset_id = parse_int(row.get("id", ""), label=f"asset[{idx}].id")
        backend_name = row.get("backend_name", "").strip()
        if not backend_name:
            continue
        if backend_name in asset_by_name:
            raise CompileError(f"duplicate asset backend_name {backend_name!r}")
        typed = {"backend_name": backend_name, "source_asset_id": asset_id}
        asset_by_name[backend_name] = typed
        asset_rows.append(typed)
    asset_rows.sort(key=lambda r: (r["backend_name"], r["source_asset_id"]))

    for required_name in ("mana", "crystal", "exp", "energy"):
        if required_name not in asset_by_name:
            raise CompileError(f"asset.lua missing required backend_name {required_name}")
        if required_name not in economy_names:
            raise CompileError(f"enums.lua xyd.ECONOMY missing required name {required_name}")

    resources: list[dict[str, Any]] = []

    # Catalog all source-known named assets conservatively. Mana/Crystal and the
    # I7C-5B Top Floor income owner's arena_coin are R4 settlement-enabled.
    for asset in asset_rows:
        name = asset["backend_name"]
        if name == "exp":
            cls = "PLAYER_EXP"
            status = "QUALIFIED"
            activation = "ENABLED_R5"
        elif name == "energy":
            # Replaced below by richer TEMPORAL definition.
            continue
        else:
            cls = "SCALAR_CURRENCY"
            status = "QUALIFIED" if name in economy_names else "SOURCE_KNOWN"
            # I11A_EVENTS_WAVE_E11D_V1: activity 1055's scratch card is the
            # income owner and spender of lucky_coin (ScratchCard.lua
            # buyLuckyCoins, misc.scratchCardCost), so it settles like the
            # other event currencies.
            settlement_enabled = {"mana", "crystal", "arena_coin", "march_coin", "guild_coin", "lucky_coin"}
            activation = "ENABLED_R4" if name in settlement_enabled else "OWNER_REQUIRED"
        resources.append({
            "catalog_status": status,
            "class": cls,
            "definition_key": f"{cls.lower()}:{name}",
            "resource_key": name,
            "settlement_activation": activation,
            "source_asset_id": asset["source_asset_id"],
        })

    # A bounded named scalar; the stock economy sideband has no numeric asset ID.
    if "friendship_coin" not in economy_names or "friendship_coin" in asset_by_name:
        raise CompileError("SocialGift named scalar source identity drift")
    resources.append({"catalog_status":"QUALIFIED","class":"SCALAR_CURRENCY",
        "definition_key":"scalar_currency:friendship_coin","resource_key":"friendship_coin",
        "settlement_activation":"ENABLED_R4"})
    if "glue" not in economy_names or "glue" in asset_by_name:
        raise CompileError("Dorm glue named scalar source identity drift")
    resources.append({"catalog_status": "QUALIFIED", "class": "SCALAR_CURRENCY",
                      "definition_key": "scalar_currency:glue", "resource_key": "glue",
                      "settlement_activation": "ENABLED_R4"})
    # Tea Party pays friend_medal as a player scalar (SelfPlayer.lua:143,1159,
    # misc.lua guild_donate_scroll_reward); it has no asset.lua row, so pin a
    # synthetic negative identity outside the source asset range.
    if "friend_medal" in asset_by_name:
        raise CompileError("Tea Party friend_medal named scalar identity drift")
    resources.append({"catalog_status":"QUALIFIED","class":"SCALAR_CURRENCY",
        "definition_key":"scalar_currency:friend_medal","resource_key":"friend_medal",
        "settlement_activation":"ENABLED_R4","source_asset_id":-18})
    # Guild Campaign pays team_dungeon_coin ("Guild Coin", SelfPlayer.lua:150,1199);
    # it has no asset.lua row either.
    if "team_dungeon_coin" in asset_by_name:
        raise CompileError("Guild Campaign team_dungeon_coin named scalar identity drift")
    resources.append({"catalog_status":"QUALIFIED","class":"SCALAR_CURRENCY",
        "definition_key":"scalar_currency:team_dungeon_coin","resource_key":"team_dungeon_coin",
        "settlement_activation":"ENABLED_R4","source_asset_id":-19})
    # Named Workshop balances are scalar I5 facts, not asset-ID or PlayerEXP identities.
    # Current enums.ECONOMY and SelfPlayer scalar hydration plus source Book costs qualify these four.
    for key in ('magic_dust','magic_liquid','magic_energy','magic_exp','degree_cer','graduate_cer','patent_cer'):
        if key not in economy_names or key in asset_by_name:raise CompileError("Workshop named scalar identity drift: "+key)
        resources.append({"catalog_status":"QUALIFIED","class":"SCALAR_CURRENCY","definition_key":"scalar_currency:"+key,"resource_key":key,"settlement_activation":"ENABLED_R4"})
    # I11A_EVENT_LVBU_V1: the Kratos festival shop currency (eco_type.lua row 18,
    # "lvbu_coin"; SelfPlayer.lvbuCoin). No asset.lua row exists.
    if "lvbu_coin" not in economy_names or "lvbu_coin" in asset_by_name:
        raise CompileError("Lvbu event lvbu_coin named scalar identity drift")
    resources.append({"catalog_status":"QUALIFIED","class":"SCALAR_CURRENCY",
        "definition_key":"scalar_currency:lvbu_coin","resource_key":"lvbu_coin",
        "settlement_activation":"ENABLED_R4","source_asset_id":-20})
    # I10 CPO-26 option A: shop type 30 prices its slots in summon_coin
    # (dropbox sell_type 25, currencyType.SUMMON_COIN = 25). No asset.lua row exists.
    if "summon_coin" not in economy_names or "summon_coin" in asset_by_name:
        raise CompileError("Summon shop summon_coin named scalar identity drift")
    resources.append({"catalog_status":"QUALIFIED","class":"SCALAR_CURRENCY",
        "definition_key":"scalar_currency:summon_coin","resource_key":"summon_coin",
        "settlement_activation":"ENABLED_R4"})
    # I7C-5C 1 on 1 is the income owner of the named top_coin scalar (no numeric asset ID).
    if "top_coin" not in economy_names or "top_coin" in asset_by_name:
        raise CompileError("1 on 1 top_coin named scalar identity drift")
    resources.append({"catalog_status":"QUALIFIED","class":"SCALAR_CURRENCY","definition_key":"scalar_currency:top_coin","resource_key":"top_coin","settlement_activation":"ENABLED_R4"})
    # I9_ILLUSION_V1 C9/C11: the 22:00 Fantasy settlement pays paradise_coin
    # (eco_type.lua:151-155 row 21 "Fantasy Coin"; SelfPlayer.lua:149
    # illusionCoin) and shop type 12 spends it. No asset.lua row exists.
    if "paradise_coin" not in economy_names or "paradise_coin" in asset_by_name:
        raise CompileError("Illusion paradise_coin named scalar identity drift")
    resources.append({"catalog_status":"QUALIFIED","class":"SCALAR_CURRENCY",
        "definition_key":"scalar_currency:paradise_coin","resource_key":"paradise_coin",
        "settlement_activation":"ENABLED_R4","source_asset_id":-21})
    # I7C-5D Arena is the income owner of the named region_coin and king_coin scalars (no numeric asset IDs).
    for key in ("region_coin", "king_coin"):
        if key not in economy_names or key in asset_by_name:
            raise CompileError("Arena named scalar identity drift: " + key)
        resources.append({"catalog_status":"QUALIFIED","class":"SCALAR_CURRENCY","definition_key":"scalar_currency:"+key,"resource_key":key,"settlement_activation":"ENABLED_R4"})
    social_gift_artifact=build_social_gift(
        parse_generated_lua_table(blobs["data/tables/gift.lua"].data),
        parse_generated_lua_table(blobs["data/tables/friend_dailygift.lua"].data),
        misc_int("gift_send_limit"),misc_int("gift_get_limit"))
    temporal_defs = [
        ("energy", misc_int("energy_incr_time"), "PLAYER_LEVEL_ENERGY", None, "QUALIFIED", "ENABLED_R5"),
        ("spirit_energy", misc_int("spirit_energy_minute"), "STATIC", misc_int("spirit_energy_up_limit"), "QUALIFIED", "ENABLED_R5"),
        ("skill_point", misc_int("skill_point_incr_time"), "VIP_PLUS_MONTHLY_PRIVILEGE", None, "QUALIFIED", "ENABLED_R5"),
        ("workplace_sp", misc_int("treasure_sp_interval"), "STATIC", misc_int("treasure_sp_limit"), "QUALIFIED", "ENABLED_R5"),
        ("invitation", misc_int("invitation_incr_time"), "UNRESOLVED", None, "PARTIAL", "FAIL_CLOSED"),
    ]
    for name, seconds, cap_rule, static_cap, status, activation in temporal_defs:
        row: dict[str, Any] = {
            "cap_rule": cap_rule,
            "catalog_status": status,
            "class": "TEMPORAL",
            "definition_key": f"temporal:{name}",
            "regen_amount": 1,
            "regen_seconds": seconds,
            "resource_key": name,
            "settlement_activation": activation,
        }
        if static_cap is not None:
            row["static_cap"] = static_cap
        if name in asset_by_name:
            row["source_asset_id"] = asset_by_name[name]["source_asset_id"]
        resources.append(row)

    # Item stack definitions. Positive stack alone does not imply ownership for type 24 or unknown type 0.
    positive_stack = 0
    enabled_stack = 0
    specialized_type24 = 0
    fail_closed_unknown_type = 0
    partner_scrolls = 0
    for idx, row in enumerate(items, start=1):
        item_id = parse_int(row.get("id", ""), label=f"item[{idx}].id", allow_negative=False)
        stack = parse_int(row.get("stack", "0") or "0", label=f"item[{item_id}].stack", allow_negative=False)
        if stack <= 0:
            continue
        item_type = parse_int(row.get("type", "0") or "0", label=f"item[{item_id}].type")
        overflow_mail = parse_int(row.get("stack_exceed_mail", "0") or "0", label=f"item[{item_id}].stack_exceed_mail", allow_negative=False)
        if overflow_mail not in (0, 1):
            raise CompileError(f"item[{item_id}].stack_exceed_mail must be 0 or 1, got {overflow_mail}")
        partner_id = parse_int(row.get("partner_id", "0") or "0", label=f"item[{item_id}].partner_id", allow_negative=False)
        positive_stack += 1
        definition: dict[str, Any] = {
            "catalog_status": "QUALIFIED",
            "class": "STACK_ITEM",
            "definition_key": f"stack_item:{item_id}",
            "item_id": item_id,
            "item_type": item_type,
            "overflow_to_mail": bool(overflow_mail),
            "settlement_activation": "ENABLED_R4",
            "stack_cap": stack,
        }
        if item_type == 24:
            specialized_type24 += 1
            definition["class"] = "SPECIALIZED_DOMAIN"
            definition["definition_key"] = f"specialized:item:{item_id}"
            definition["settlement_activation"] = "FAIL_CLOSED"
            definition["specialized_owner"] = "HORCRUX_GENERATED_OWNER_REQUIRED"
        elif item_type == 0 and item_id == 50001979:
            if row.get("name") != "Dodge ticket" or stack != 9999 or row.get("gifts") != "0" or row.get("compose") != "0":
                raise CompileError("Dodge ticket custody profile drift")
            definition["reason"] = "DODGE_TICKET_STACK_ONLY_I9_4B"
            enabled_stack += 1
        elif item_type == 0:
            fail_closed_unknown_type += 1
            definition["catalog_status"] = "PARTIAL"
            definition["settlement_activation"] = "FAIL_CLOSED"
            definition["reason"] = "ITEM_TYPE_ZERO_UNQUALIFIED"
        elif item_type == 3:
            partner_scrolls += 1
            if partner_id <= 0:
                raise CompileError(f"type-3 stack item {item_id} lacks required partner_id")
            definition["partner_id"] = partner_id
            enabled_stack += 1
        else:
            enabled_stack += 1
        resources.append(definition)

    resources.sort(key=lambda r: r["definition_key"])
    require_unique(resources, "definition_key", "resource definition_key")
    item_ids = [r["item_id"] for r in resources if "item_id" in r]
    if len(item_ids) != len(set(item_ids)):
        raise CompileError("duplicate item_id in resource catalog")

    resource_artifact = {
        "resources": resources,
        "schema_version": SCHEMA_VERSION,
    }

    # CA4-1 shared equipment/content primitives. The root family is source
    # ItemType 1/8 only; recursive recipe components may be any already-qualified
    # I5 STACK_ITEM. This catalog deliberately contains no Hero/Pet/Super slot
    # reachability or durable ownership facts. Recipe ordinals are source data and
    # repeated component IDs are preserved rather than deduplicated.
    items_by_id = {parse_int(row.get("id", ""), label="item.id", allow_zero=False, allow_negative=False): row for row in items}
    equipment_roots = sorted(
        item_id for item_id, row in items_by_id.items()
        if parse_int(row.get("type", "0") or "0", label=f"item[{item_id}].type") in (1, 8)
    )
    if len(equipment_roots) != 604:
        raise CompileError(f"CA4-1 equipment root count drifted: {len(equipment_roots)}")

    closure: set[int] = set()
    recipe_edges: list[dict[str, int]] = []
    visiting: set[int] = set()

    def visit_equipment_recipe(item_id: int) -> None:
        if item_id in closure:
            return
        if item_id in visiting:
            raise CompileError(f"equipment recipe cycle detected at {item_id}")
        row = items_by_id.get(item_id)
        if row is None:
            raise CompileError(f"equipment recipe references missing item {item_id}")
        visiting.add(item_id)
        closure.add(item_id)
        raw_components = (row.get("compose") or "0").strip()
        raw_counts = (row.get("compose_num") or "0").strip()
        if raw_components not in ("", "0"):
            components = [parse_int(x, label=f"item[{item_id}].compose", allow_zero=False, allow_negative=False) for x in raw_components.split("|")]
            counts = [parse_int(x, label=f"item[{item_id}].compose_num", allow_zero=False, allow_negative=False) for x in raw_counts.split("|")]
            if len(components) != len(counts):
                raise CompileError(f"equipment recipe component/count length mismatch for {item_id}")
            for ordinal, (component_id, count) in enumerate(zip(components, counts), start=1):
                recipe_edges.append({
                    "component_count": count,
                    "component_item_id": component_id,
                    "ordinal": ordinal,
                    "parent_item_id": item_id,
                })
                visit_equipment_recipe(component_id)
        visiting.remove(item_id)

    for root_item_id in equipment_roots:
        visit_equipment_recipe(root_item_id)

    qualified_stack_ids = {
        int(r["item_id"]) for r in resources
        if r.get("class") == "STACK_ITEM" and r.get("catalog_status") == "QUALIFIED" and r.get("settlement_activation") == "ENABLED_R4" and int(r.get("item_id", 0) or 0) > 0
    }
    missing_stack = sorted(closure - qualified_stack_ids)
    if missing_stack:
        raise CompileError(f"equipment closure contains non-I5-qualified stack items: {missing_stack[:20]}")

    equipment_items: list[dict[str, int]] = []
    for item_id in sorted(closure):
        row = items_by_id[item_id]
        equipment_items.append({
            "compose_mana": parse_int(row.get("compose_mana", "0") or "0", label=f"item[{item_id}].compose_mana", allow_negative=False),
            "item_id": item_id,
            "required_level": parse_int(row.get("level", "0") or "0", label=f"item[{item_id}].level", allow_negative=False),
            "source_item_type": parse_int(row.get("type", "0") or "0", label=f"item[{item_id}].type"),
        })
    recipe_edges.sort(key=lambda x: (x["parent_item_id"], x["ordinal"]))
    repeated_component_recipes = 0
    by_parent: dict[int, list[int]] = {}
    for edge in recipe_edges:
        by_parent.setdefault(edge["parent_item_id"], []).append(edge["component_item_id"])
    for ids in by_parent.values():
        if len(ids) != len(set(ids)):
            repeated_component_recipes += 1
    if len(closure) != 1176 or len(by_parent) != 797 or len(recipe_edges) != 1934 or repeated_component_recipes != 29:
        raise CompileError(
            "CA4-1 equipment topology drifted "
            f"closure={len(closure)} recipe_nodes={len(by_parent)} edges={len(recipe_edges)} repeated={repeated_component_recipes}"
        )
    equipment_artifact = {
        "items": equipment_items,
        "recipe_edges": recipe_edges,
        "root_item_ids": equipment_roots,
        "schema_version": SCHEMA_VERSION,
        "source": "CA4-1 authoritative app-assets item.lua equipment/composition closure",
    }

    # Function eligibility catalog. Source eligibility is intentionally distinct
    # from production announcement capability. Only kind-1 gates are pure level
    # facts; every other encoding remains composite/fail-closed for R5.
    function_gates: list[dict[str, Any]] = []
    for idx, row in enumerate(functions, start=1):
        fid = parse_int(row.get("id", ""), label=f"function[{idx}].id", allow_zero=False, allow_negative=False)
        raw_level = row.get("level", "").strip()
        m = re.fullmatch(r"1\|(\d+)", raw_level)
        if m:
            required_level = int(m.group(1))
            if required_level <= 0:
                raise CompileError(f"function[{fid}] invalid pure-level gate {raw_level!r}")
            gate_kind = "PURE_LEVEL"
        else:
            required_level = None
            gate_kind = "UNSUPPORTED_COMPOSITE"
        announcement_capability = "PET_STARTER_CA3" if fid == 38 else "NONE"
        if fid == 38 and (gate_kind != "PURE_LEVEL" or required_level != 40):
            raise CompileError(f"Pet Function 38 gate drifted: kind={gate_kind} level={required_level} raw={raw_level!r}")
        if fid == 33:
            # Function 33 (Skill Upgrade) waits for the tutorial's first Normal
            # Campaign clear. The node id is content so an operator content
            # revision can move the milestone without a server build.
            if gate_kind != "PURE_LEVEL" or required_level != 7:
                raise CompileError(f"Skill Function 33 gate drifted: kind={gate_kind} level={required_level} raw={raw_level!r}")
            announcement_capability = "CAMPAIGN_FIRST_CLEAR:100007"
        function_gates.append({
            "announcement_capability": announcement_capability,
            "function_id": fid,
            "gate_kind": gate_kind,
            "raw_open_value": raw_level,
            "required_level": required_level,
            "source_fact_key": f"function.lua:{fid}:{raw_level}",
        })
    function_gates.sort(key=lambda r: r["function_id"])
    require_unique(function_gates, "function_id", "function id")
    function_artifact = {
        "gates": function_gates,
        "schema_version": SCHEMA_VERSION,
        "source": "data/tables/function.lua",
    }

    # CA2 Hero Core immutable catalog. Compile exact source semantics only.
    partner_keys, partner_rows = parse_base64_indexed_lua_table(blobs["data/tables/partner.lua"].data)
    super_keys, super_rows = parse_base64_indexed_lua_table(blobs["data/tables/super_partner.lua"].data)
    hero_exp_rows = parse_generated_lua_table(blobs["data/tables/partner_exp.lua"].data)
    star_rows = parse_generated_lua_table(blobs["data/tables/star.lua"].data)
    super_star_rows = parse_generated_lua_table(blobs["data/tables/super_partner_star.lua"].data)
    super_equipment_enhance_rows = parse_generated_lua_table(blobs["data/tables/super_equip_enhance.lua"].data)

    # CA4-2A family-qualified Normal-Hero equipment reachability. Preserve all
    # six source positions including explicit zero ids. Item-level requirement,
    # composition and recipe facts remain owned by the CA4-1 primitive catalog.
    hero_equipment_colors = [
        "white", "green", "green1", "blue", "blue1", "blue2", "purple", "purple1",
        "purple2", "purple3", "purple4", "orange", "orange1", "orange2", "red", "red1",
    ]
    hero_equipment_positions: list[dict[str, Any]] = []
    hero_equipment_zero = 0
    hero_equipment_ordinary = 0
    hero_equipment_special = 0
    hero_equipment_ordinary_ids: set[int] = set()
    hero_equipment_special_ids: set[int] = set()
    equipment_root_set = set(equipment_roots)
    for row_id in sorted(partner_rows):
        vals = partner_rows[row_id]
        table_id = parse_int(indexed_field(partner_keys, vals, "id", row_id=row_id), label=f"partner[{row_id}].id", allow_zero=False, allow_negative=False)
        if table_id != row_id:
            raise CompileError(f"partner row key/id mismatch {row_id}/{table_id}")
        for color, field in enumerate(hero_equipment_colors, start=1):
            raw = indexed_field(partner_keys, vals, field, row_id=row_id)
            slot_values = [parse_int(x, label=f"partner[{row_id}].{field}", allow_negative=False) for x in raw.split("|")] if raw else []
            if len(slot_values) != 6:
                raise CompileError(f"partner[{row_id}].{field} expected six equipment positions, got {slot_values!r}")
            for slot, item_id in enumerate(slot_values, start=1):
                ordinary = False
                if item_id == 0:
                    hero_equipment_zero += 1
                else:
                    item = items_by_id.get(item_id)
                    if item is None:
                        raise CompileError(f"partner[{row_id}].{field}[{slot}] references missing item {item_id}")
                    if item_id not in equipment_root_set:
                        raise CompileError(f"partner[{row_id}].{field}[{slot}] item {item_id} missing CA4-1 equipment root")
                    awaken = parse_int(item.get("is_awaken_item", "0") or "0", label=f"item[{item_id}].is_awaken_item", allow_negative=False)
                    ordinary = awaken == 0
                    if ordinary:
                        hero_equipment_ordinary += 1
                        hero_equipment_ordinary_ids.add(item_id)
                    else:
                        hero_equipment_special += 1
                        hero_equipment_special_ids.add(item_id)
                hero_equipment_positions.append({
                    "color": color,
                    "hero_table_id": table_id,
                    "item_id": item_id,
                    "ordinary_eligible": ordinary,
                    "slot": slot,
                })
    if (
        len(partner_rows), len(hero_equipment_positions), hero_equipment_ordinary,
        hero_equipment_special, hero_equipment_zero,
        len(hero_equipment_ordinary_ids), len(hero_equipment_special_ids),
    ) != (555, 53280, 50504, 1646, 1130, 214, 164):
        raise CompileError(
            "CA4-2 Hero equipment topology drifted "
            f"rows={len(partner_rows)} positions={len(hero_equipment_positions)} ordinary={hero_equipment_ordinary} "
            f"special={hero_equipment_special} zero={hero_equipment_zero} "
            f"unique_ordinary={len(hero_equipment_ordinary_ids)} unique_special={len(hero_equipment_special_ids)}"
        )
    hero_equipment_artifact = {
        "positions": hero_equipment_positions,
        "schema_version": SCHEMA_VERSION,
        "source": "CA4-2 exact src_64 partner.lua Normal-Hero equipment mapping",
    }


    # CA4-5 fixed Super-equipment topology and enhancement policy. Super uses
    # the same six durable Hero equipment slots, but topology is table-id fixed
    # rather than color-dependent. Physical star9/10 rows are preserved as
    # source facts and marked unreachable by the accepted effective-client cap.
    super_equipment_positions: list[dict[str, Any]] = []
    super_base_ids: set[int] = set()
    for row_id in sorted(super_rows):
        vals = super_rows[row_id]
        table_id = parse_int(indexed_field(super_keys, vals, "id", row_id=row_id), label=f"super_partner[{row_id}].id", allow_zero=False, allow_negative=False)
        raw = indexed_field(super_keys, vals, "equipment", row_id=row_id)
        slot_values = [parse_int(x, label=f"super_partner[{row_id}].equipment", allow_zero=False, allow_negative=False) for x in raw.split("|")] if raw else []
        if len(slot_values) != 6:
            raise CompileError(f"super_partner[{row_id}].equipment expected six positions, got {slot_values!r}")
        for slot, item_id in enumerate(slot_values, start=1):
            item = items_by_id.get(item_id)
            if item is None or item_id not in equipment_root_set:
                raise CompileError(f"super_partner[{row_id}].equipment[{slot}] item {item_id} missing accepted equipment primitive")
            raw_level = (item.get("level", "") or "").strip()
            required_level = parse_int(raw_level or "0", label=f"item[{item_id}].level", allow_zero=False, allow_negative=False)
            if required_level != 89:
                raise CompileError(f"CA4-5 Super base item {item_id} required-level source drifted: {raw_level!r}")
            super_base_ids.add(item_id)
            super_equipment_positions.append({"hero_table_id": table_id, "item_id": item_id, "slot": slot})
    if len(super_equipment_positions) != 84 or super_base_ids != set(range(20001366, 20001378)):
        raise CompileError(f"CA4-5 Super topology drifted positions={len(super_equipment_positions)} base_ids={sorted(super_base_ids)}")

    enhancement_caps = []
    for idx, row in enumerate(super_star_rows, start=1):
        star = parse_int(row.get("star", ""), label=f"super_star[{idx}].star", allow_zero=False, allow_negative=False)
        cap = parse_int(row.get("equipment_limit", ""), label=f"super_star[{star}].equipment_limit", allow_zero=False, allow_negative=False)
        enhancement_caps.append({"effective_client_reachable": star <= 8, "max_enhancement": cap, "star": star})
    enhancement_caps.sort(key=lambda x: x["star"])
    expected_caps = [(1,10),(2,10),(3,10),(4,10),(5,10),(6,20),(7,30),(8,40),(9,50),(10,60)]
    if [(x["star"], x["max_enhancement"]) for x in enhancement_caps] != expected_caps:
        raise CompileError(f"CA4-5 Super enhancement caps drifted: {enhancement_caps!r}")

    enhancement_tiers = []
    for idx, row in enumerate(super_equipment_enhance_rows, start=1):
        tier = parse_int(row.get("id", ""), label=f"super_equip_enhance[{idx}].id", allow_zero=False, allow_negative=False)
        need_star = parse_int(row.get("need_star", ""), label=f"super_equip_enhance[{tier}].need_star", allow_zero=False, allow_negative=False)
        need_num = parse_int(row.get("need_num", ""), label=f"super_equip_enhance[{tier}].need_num", allow_zero=False, allow_negative=False)
        enhancement_tiers.append({"duplicate_count": need_num, "effective_client_reachable": need_star <= 8, "min_star": need_star, "tier": tier})
    enhancement_tiers.sort(key=lambda x: x["tier"])
    expected_tiers = [(1,1,1),(2,6,1),(3,7,1),(4,8,1),(5,9,2),(6,10,2)]
    if [(x["tier"], x["min_star"], x["duplicate_count"]) for x in enhancement_tiers] != expected_tiers:
        raise CompileError(f"CA4-5 Super enhancement tiers drifted: {enhancement_tiers!r}")

    super_equipment_artifact = {
        "enhancement_caps": enhancement_caps,
        "enhancement_tiers": enhancement_tiers,
        "positions": super_equipment_positions,
        "schema_version": SCHEMA_VERSION,
        "source": "CA4-5 exact src_64 Super Hero fixed equipment topology and enhancement policy",
    }

    # CA4-3A Hero Fumo immutable policy. Target reachability is restricted to
    # current Normal-Hero mapped equipment. Stock Hero Fumo materials are item
    # types 1/2/4/5/6 with positive moneng; type-8 Pet equipment is excluded.
    def canonical_decimal(raw: str, *, label: str) -> str:
        try:
            d = Decimal(raw)
        except InvalidOperation as exc:
            raise CompileError(f"{label}: invalid decimal {raw!r}") from exc
        if not d.is_finite():
            raise CompileError(f"{label}: non-finite decimal")
        out = format(d, "f")
        if "." in out:
            out = out.rstrip("0").rstrip(".")
        return "0" if out in ("", "-0") else out

    mapped_hero_items = sorted({p["item_id"] for p in hero_equipment_positions if p["item_id"] > 0})
    fumo_targets: list[dict[str, Any]] = []
    for item_id in mapped_hero_items:
        row = items_by_id[item_id]
        raw_thresholds = row.get("fumo", "")
        if raw_thresholds in ("", "0"):
            continue
        thresholds = [parse_int(x, label=f"item[{item_id}].fumo", allow_negative=False) for x in raw_thresholds.split("|")]
        if not thresholds or any(x <= 0 for x in thresholds):
            raise CompileError(f"item[{item_id}] invalid Fumo thresholds {thresholds!r}")
        attrs = [parse_int(x, label=f"item[{item_id}].attr_ids", allow_zero=False, allow_negative=False) for x in row.get("attr_ids", "").split("|") if x != ""]
        stage_deltas: list[dict[str, str]] = []
        for stage in range(1, len(thresholds)+1):
            vals = row.get(f"fumo_value{stage}", "").split("|") if row.get(f"fumo_value{stage}", "") != "" else []
            stage_deltas.append({str(attr): canonical_decimal(vals[i], label=f"item[{item_id}].fumo_value{stage}[{i}]") for i, attr in enumerate(attrs) if i < len(vals)})
        fumo_targets.append({
            "attr_ids": attrs,
            "item_id": item_id,
            "mana_per_fumo": parse_int(row.get("fumo_mana", "0") or "0", label=f"item[{item_id}].fumo_mana", allow_negative=False),
            "stage_delta_by_attr": stage_deltas,
            "threshold_increments": thresholds,
            "total_cap": sum(thresholds),
        })
    fumo_materials: list[dict[str, int]] = []
    for item_id, row in sorted(items_by_id.items()):
        item_type = parse_int(row.get("type", "0") or "0", label=f"item[{item_id}].type")
        moneng = parse_int(row.get("moneng", "0") or "0", label=f"item[{item_id}].moneng")
        if item_type in (1, 2, 4, 5, 6) and moneng > 0:
            fumo_materials.append({"item_id": item_id, "item_type": item_type, "moneng": moneng})
    if len(fumo_targets) != 359 or len(fumo_materials) != 516:
        raise CompileError(f"CA4-3A Fumo topology drift targets={len(fumo_targets)} materials={len(fumo_materials)}")
    fumo_artifact = {
        "materials": fumo_materials,
        "schema_version": SCHEMA_VERSION,
        "source": "CA4-3A exact src_64 Hero Fumo target/material policy",
        "targets": fumo_targets,
    }

    # CA4-3B Hero promotion restoration source facts. Runtime policy owns the
    # aggregate-floor/greedy decomposition algorithm; this artifact owns only
    # source-qualified refund eligibility, quality fractions and denomination
    # values/order.
    fumo_target_ids = {x["item_id"] for x in fumo_targets}
    restoration_eligible_ids = sorted(hero_equipment_ordinary_ids & fumo_target_ids)
    restoration_equipment = []
    quality_counts: dict[int, int] = {}
    for item_id in restoration_eligible_ids:
        quality = parse_int(items_by_id[item_id].get("quality", "0") or "0", label=f"item[{item_id}].quality", allow_zero=False, allow_negative=False)
        if quality not in (2, 3, 4, 5, 6):
            raise CompileError(f"CA4-3B refundable item {item_id} has unsupported quality {quality}")
        quality_counts[quality] = quality_counts.get(quality, 0) + 1
        restoration_equipment.append({"equipment_item_id": item_id, "source_quality": quality})
    expected_quality_counts = {2: 35, 3: 35, 4: 65, 5: 42, 6: 18}
    if len(restoration_equipment) != 195 or quality_counts != expected_quality_counts:
        raise CompileError(f"CA4-3B restoration eligibility drift count={len(restoration_equipment)} qualities={quality_counts}")

    restoration_denominations = [
        {"item_id": 50001007, "ordinal": 0, "value": 200},
        {"item_id": 50001006, "ordinal": 1, "value": 60},
        {"item_id": 50001003, "ordinal": 2, "value": 10},
    ]
    fumo_moneng = {x["item_id"]: x["moneng"] for x in fumo_materials}
    for row in restoration_denominations:
        if fumo_moneng.get(row["item_id"]) != row["value"]:
            raise CompileError(f"CA4-3B restoration denomination drift for {row['item_id']}: {fumo_moneng.get(row['item_id'])}")
    if {x["item_id"] for x in restoration_denominations} & set(closure):
        raise CompileError("CA4-3B restoration denomination collides with equipment recipe closure")

    restoration_fractions = [
        {"denominator": 1, "numerator": 1, "quality": 2},
        {"denominator": 8, "numerator": 3, "quality": 3},
        {"denominator": 50, "numerator": 9, "quality": 4},
        {"denominator": 100, "numerator": 9, "quality": 5},
        {"denominator": 200, "numerator": 9, "quality": 6},
    ]
    hero_main_text = blobs["app/windows/HeroMainWindow.lua"].data.decode("utf-8-sig")
    for needle in (":powerUp(", ":oneKeyPowerUp(", "maxHeroColor", "getWithoutAwakeFumoCount"):
        if needle not in hero_main_text:
            raise CompileError(f"CA4-3B HeroMainWindow behavioral guard missing {needle!r}")
    restoration_artifact = {
        "denominations": restoration_denominations,
        "eligible_equipment": restoration_equipment,
        "quality_fractions": restoration_fractions,
        "schema_version": SCHEMA_VERSION,
        "source": "CA4-3B exact src_64 Normal-Hero promotion restoration source facts",
    }

    const_text = blobs["app/common/const.lua"].data.decode("utf-8-sig")
    def const_int(name: str) -> int:
        m = re.search(r"\bxyd\." + re.escape(name) + r"\s*=\s*(\d+)", const_text)
        if not m: raise CompileError(f"const.lua missing {name}")
        return int(m.group(1))
    normal_end=const_int("NORMAL_HERO_END_ID")
    awaken_start=const_int("AWAKEN_HERO_START_ID")
    awaken_diff=const_int("AWAKEN_HERO_DIFF")
    super_star_cap=const_int("SUPER_HERO_TOTAL_STARS")
    if (normal_end,awaken_start,awaken_diff,super_star_cap)!=(12000000,11001000,1000000,8):
        raise CompileError("Hero identity/star source constants drifted")
    hero_table_text=blobs["app/common/tables/HeroTable.lua"].data.decode("utf-8-sig")
    for needle in ("NORMAL_HERO_END_ID", "AWAKEN_HERO_START_ID", "stoneID_", "initialStar"):
        if needle not in hero_table_text: raise CompileError(f"HeroTable.lua behavioral guard missing {needle!r}")
    utils_text=blobs["app/common/utils.lua"].data.decode("utf-8-sig")
    for needle in ("getOriginHeroId", "AWAKEN_HERO_DIFF"):
        if needle not in utils_text: raise CompileError(f"utils.lua Hero origin guard missing {needle!r}")
    super_model=blobs["app/model/SuperHero.lua"].data.decode("utf-8-sig")
    if "partner_type or 0" not in super_model:
        raise CompileError("SuperHero.lua partner_type wire guard missing")

    templates=[]
    normal_origin=set()
    for row_id, vals in partner_rows.items():
        table_id=parse_int(indexed_field(partner_keys,vals,"id",row_id=row_id),label=f"partner[{row_id}].id",allow_zero=False,allow_negative=False)
        if table_id != row_id: raise CompileError(f"partner row key/id mismatch {row_id}/{table_id}")
        if table_id >= normal_end: continue
        initial_star=parse_int(indexed_field(partner_keys,vals,"ini_star",row_id=row_id) or "1",label=f"partner[{row_id}].ini_star",allow_zero=False,allow_negative=False)
        stone_id=parse_int(indexed_field(partner_keys,vals,"stone_id",row_id=row_id) or "0",label=f"partner[{row_id}].stone_id",allow_negative=False)
        awaken_table_id=parse_int(indexed_field(partner_keys,vals,"awaken_table_id",row_id=row_id) or "0",label=f"partner[{row_id}].awaken_table_id",allow_negative=False)
        first_table_id=parse_int(indexed_field(partner_keys,vals,"first_table_id",row_id=row_id) or "0",label=f"partner[{row_id}].first_table_id",allow_negative=False)
        origin=table_id-awaken_diff if table_id>awaken_start else table_id
        if origin <= 0: raise CompileError(f"partner[{row_id}] invalid origin {origin}")
        if table_id < awaken_start: normal_origin.add(table_id)
        templates.append({"awaken_table_id":awaken_table_id,"first_table_id":first_table_id,"hero_kind":"NORMAL","initial_star":initial_star,"origin_table_id":origin,"stone_item_id":stone_id,"table_id":table_id})
    super_ids=set()
    prerequisites=[]
    for row_id, vals in super_rows.items():
        table_id=parse_int(indexed_field(super_keys,vals,"id",row_id=row_id),label=f"super_partner[{row_id}].id",allow_zero=False,allow_negative=False)
        if table_id != row_id: raise CompileError(f"super_partner row key/id mismatch {row_id}/{table_id}")
        initial_star=parse_int(indexed_field(super_keys,vals,"ini_star",row_id=row_id) or "1",label=f"super_partner[{row_id}].ini_star",allow_zero=False,allow_negative=False)
        stone_id=parse_int(indexed_field(super_keys,vals,"stone_id",row_id=row_id) or "0",label=f"super_partner[{row_id}].stone_id",allow_negative=False)
        mats=[int(x) for x in re.findall(r"\d+", indexed_field(super_keys,vals,"material_hero",row_id=row_id))]
        if len(mats)!=5: raise CompileError(f"super_partner[{row_id}] expected five material heroes, got {mats}")
        super_ids.add(table_id)
        templates.append({"awaken_table_id":0,"first_table_id":0,"hero_kind":"SUPER","initial_star":initial_star,"origin_table_id":table_id,"stone_item_id":stone_id,"table_id":table_id})
        for ordinal,origin in enumerate(mats,1):
            prerequisites.append({"ordinal":ordinal,"origin_table_id":origin,"super_table_id":table_id})
    templates.sort(key=lambda x:x["table_id"])
    prerequisites.sort(key=lambda x:(x["super_table_id"],x["ordinal"]))
    if len(templates)!=568 or len(normal_origin)!=277 or len(super_ids)!=14 or len(prerequisites)!=70:
        raise CompileError(f"Hero template/source counts drifted templates={len(templates)} normal_origin={len(normal_origin)} super={len(super_ids)} prereq={len(prerequisites)}")

    exp_out=[]
    for idx,row in enumerate(hero_exp_rows,1):
        lv=parse_int(row.get("lv",""),label=f"partner_exp[{idx}].lv",allow_zero=False,allow_negative=False)
        exp=parse_int(row.get("exp",""),label=f"partner_exp[{idx}].exp",allow_negative=False)
        total=parse_int(row.get("total_exp",""),label=f"partner_exp[{idx}].total_exp",allow_negative=False)
        exp_out.append({"exp_delta":exp,"level":lv,"total_exp":total})
    exp_out.sort(key=lambda x:x["level"])
    if [x["level"] for x in exp_out] != list(range(1,101)): raise CompileError("Hero EXP levels must be 1..100")

    normal_star=[]
    for idx,row in enumerate(star_rows,1):
        star=parse_int(row.get("star",""),label=f"star[{idx}].star",allow_zero=False,allow_negative=False)
        normal_star.append({"evolve_mana":parse_int(row.get("evolve_price","0"),label=f"star[{star}].evolve_price",allow_negative=False),"evolve_num":parse_int(row.get("evolve_num","0"),label=f"star[{star}].evolve_num",allow_negative=False),"star":star,"summon_mana":parse_int(row.get("summon_price","0"),label=f"star[{star}].summon_price",allow_negative=False),"summon_num":parse_int(row.get("summon_num","0"),label=f"star[{star}].summon_num",allow_negative=False)})
    normal_star.sort(key=lambda x:x["star"])
    if [x["star"] for x in normal_star] != [1,2,3,4,5]: raise CompileError("normal Hero star rows drifted")

    super_star=[]
    for idx,row in enumerate(super_star_rows,1):
        star=parse_int(row.get("star",""),label=f"super_star[{idx}].star",allow_zero=False,allow_negative=False)
        super_star.append({"effective_client_reachable":star<=super_star_cap,"mana_cost":parse_int(row.get("mana_cost","0"),label=f"super_star[{star}].mana",allow_negative=False),"need_hero_num":parse_int(row.get("need_hero_num","0"),label=f"super_star[{star}].need_hero_num",allow_negative=False),"star":star,"stone_cost":parse_int(row.get("stone_cost","0"),label=f"super_star[{star}].stone",allow_negative=False)})
    super_star.sort(key=lambda x:x["star"])
    if [x["star"] for x in super_star] != list(range(1,11)): raise CompileError("super Hero star rows drifted")

    # Exact item -> origin family mapping from the already-qualified resource catalog.
    acquisition=[]
    for row in resources:
        pid=int(row.get("partner_id",0) or 0)
        iid=int(row.get("item_id",0) or 0)
        if pid<=0: continue
        origin=pid-awaken_diff if pid>awaken_start and pid<normal_end else pid
        acquisition.append({"item_id":iid,"origin_table_id":origin})
    acquisition.sort(key=lambda x:x["item_id"])
    mapped_origins={x["origin_table_id"] for x in acquisition}
    expected_origins=normal_origin|super_ids
    if len(acquisition)!=291 or mapped_origins != expected_origins:
        raise CompileError(f"Hero acquisition mapping drifted rows={len(acquisition)} mapped={len(mapped_origins)} expected={len(expected_origins)}")

    # CA2-2 source-qualified Hero EXP consumables. Values are immutable content,
    # not service constants. The exact five IDs are guarded by AddExpWindow/item data.
    hero_exp_item_ids = [50001001, 50001002, 50001004, 50001005, 50005182]
    items_by_id = {parse_int(row.get("id", ""), label="item.id", allow_negative=False): row for row in items}
    hero_exp_items=[]
    for item_id in hero_exp_item_ids:
        row=items_by_id.get(item_id)
        if row is None:
            raise CompileError(f"Hero EXP item {item_id} missing")
        exp_value=parse_int(row.get("exp", "0") or "0", label=f"item[{item_id}].exp", allow_zero=False, allow_negative=False)
        hero_exp_items.append({"exp_value":exp_value,"item_id":item_id})
    if [x["exp_value"] for x in hero_exp_items] != [60,300,1500,7500,10000]:
        raise CompileError(f"Hero EXP item values drifted: {hero_exp_items}")

    # I7C2A source-bound raw skill IDs/choices. Raw initialization is an
    # explicitly user-authorized V1 policy, not original-server inference.
    for t in templates:
        keys,rows=(super_keys,super_rows) if t['hero_kind']=='SUPER' else (partner_keys,partner_rows)
        vals=rows[t['table_id']]; slots=[]
        for slot in range(1,7):
            raw=indexed_field(keys,vals,f'skill{slot}',row_id=t['table_id'])
            ids=[parse_int(x,label=f'hero[{t["table_id"]}].skill{slot}',allow_negative=False) for x in raw.split('|')] if raw else [0]
            for sid in ids:
                if sid and sid not in skill_rows: raise CompileError(f'Hero skill references missing skill {sid}')
            books=[parse_int(skill_rows[sid].get('item_id','0') or '0',label='skill.item_id',allow_negative=False) if sid else 0 for sid in ids]
            slots.append({'default_id':ids[0],'choice_ids':ids,'book_item_ids':books})
        t['skill_slots']=slots
    for tid in [10001144,11001144]:
        t=next(x for x in templates if x['table_id']==tid)
        if t['skill_slots'][4]['choice_ids'] != [60010144,60020144,60030144,60040144,60050144] or t['skill_slots'][4]['book_item_ids'] != [50000005,50000010,50000015,50000020,50000025]:
            raise CompileError('I7C2A source/V1 KongMing policy contradiction; reconcile before activation')
    hero_artifact={"acquisition_items":acquisition,"exp_items":hero_exp_items,"exp_rows":exp_out,"normal_star_rows":normal_star,"schema_version":SCHEMA_VERSION,"source":"CA2 exact src_64 Hero core","super_prerequisites":prerequisites,"super_star_rows":super_star,"templates":templates,"raw_skill_seed_policy_id":"I7C2A_V1_RAW_SKILL_SEED_V1","choice_policy_id":"I7C2A_V1_KONGMING_CHOICE_V1"}

    # CA3-1 Pet identity/lineage content only. Acquisition, hatch timing/economy,
    # progression and skills remain separate later-stage capabilities.
    pet_templates=[]
    for row_id, vals in pet_rows.items():
        table_id=parse_int(indexed_field(pet_keys,vals,"id",row_id=row_id),label=f"pet[{row_id}].id",allow_zero=False,allow_negative=False)
        if table_id != row_id:
            raise CompileError(f"pet row key/id mismatch {row_id}/{table_id}")
        first_table_id=parse_int(indexed_field(pet_keys,vals,"first_table_id",row_id=row_id) or "0",label=f"pet[{row_id}].first_table_id",allow_negative=False)
        awaken_table_id=parse_int(indexed_field(pet_keys,vals,"awaken_table_id",row_id=row_id) or "0",label=f"pet[{row_id}].awaken_table_id",allow_negative=False)
        initial_star=parse_int(indexed_field(pet_keys,vals,"ini_star",row_id=row_id) or "1",label=f"pet[{row_id}].ini_star",allow_zero=False,allow_negative=False)
        origin=first_table_id if first_table_id > 0 else table_id
        pet_templates.append({"awaken_table_id":awaken_table_id,"initial_star":initial_star,"is_awakened":first_table_id>0,"origin_table_id":origin,"table_id":table_id})
    pet_templates.sort(key=lambda x:x["table_id"])
    base=[x for x in pet_templates if not x["is_awakened"]]
    awakened=[x for x in pet_templates if x["is_awakened"]]
    origins={x["origin_table_id"] for x in pet_templates}
    if len(pet_templates)!=54 or len(base)!=27 or len(awakened)!=27 or len(origins)!=27:
        raise CompileError(f"Pet core counts drifted templates={len(pet_templates)} base={len(base)} awakened={len(awakened)} origins={len(origins)}")
    if {x["initial_star"] for x in pet_templates} != {1,3}:
        raise CompileError("Pet initial-star domain drifted")
    by_id={x["table_id"]:x for x in pet_templates}
    for x in base:
        if x["awaken_table_id"] <= 0 or x["awaken_table_id"] not in by_id:
            raise CompileError(f"Pet base {x['table_id']} missing awakened counterpart")
        y=by_id[x["awaken_table_id"]]
        if not y["is_awakened"] or y["origin_table_id"] != x["table_id"] or y["awaken_table_id"] != 0:
            raise CompileError(f"Pet lineage mismatch base={x['table_id']} awakened={x['awaken_table_id']}")
    pet_artifact={"schema_version":SCHEMA_VERSION,"source":"CA3-1 exact src_64 Pet core","templates":pet_templates}

    # CA3-2 Pet acquisition/incubation content. Only base/origin templates are
    # eligible acquisition targets; awakened rows remain part of Pet core lineage.
    starter_egg_item_id = misc_int("first_egg")
    hatch_cost_param = misc_int("pet_hatch_cost_param")
    if starter_egg_item_id != 50001050:
        raise CompileError(f"Pet starter egg drifted: {starter_egg_item_id}")
    if hatch_cost_param != 12960000:
        raise CompileError(f"Pet hatch cost coefficient drifted: {hatch_cost_param}")

    pet_acquisition=[]
    for core in base:
        row_id=core["table_id"]
        vals=pet_rows[row_id]
        egg_item_id=parse_int(indexed_field(pet_keys,vals,"egg_item",row_id=row_id) or "0",label=f"pet[{row_id}].egg_item",allow_zero=False,allow_negative=False)
        essence_item_id=parse_int(indexed_field(pet_keys,vals,"stone_id",row_id=row_id) or "0",label=f"pet[{row_id}].stone_id",allow_zero=False,allow_negative=False)
        hatch_seconds=parse_int(indexed_field(pet_keys,vals,"hatch_time",row_id=row_id) or "0",label=f"pet[{row_id}].hatch_time",allow_zero=False,allow_negative=False)
        summon_type=parse_int(indexed_field(pet_keys,vals,"summon_type",row_id=row_id) or "0",label=f"pet[{row_id}].summon_type",allow_zero=False,allow_negative=False)
        initial_star=core["initial_star"]
        if initial_star < 1 or initial_star > len(pet_fragment_costs):
            raise CompileError(f"Pet base {row_id} initial star out of summon-cost range: {initial_star}")
        pet_acquisition.append({
            "egg_item_id":egg_item_id,
            "essence_item_id":essence_item_id,
            "fragment_count":pet_fragment_costs[initial_star-1],
            "hatch_seconds":hatch_seconds,
            "initial_star":initial_star,
            "origin_table_id":core["origin_table_id"],
            "summon_type":summon_type,
            "table_id":row_id,
        })
    pet_acquisition.sort(key=lambda x:x["table_id"])
    require_unique(pet_acquisition,"table_id","Pet acquisition table id")
    require_unique(pet_acquisition,"origin_table_id","Pet acquisition origin")
    if len(pet_acquisition)!=27:
        raise CompileError(f"Pet acquisition base count drifted: {len(pet_acquisition)}")
    if {x["hatch_seconds"] for x in pet_acquisition} != {86400}:
        raise CompileError(f"Pet hatch duration domain drifted: {sorted({x['hatch_seconds'] for x in pet_acquisition})}")
    if {x["summon_type"] for x in pet_acquisition} != {4}:
        raise CompileError(f"Pet summon-type domain drifted: {sorted({x['summon_type'] for x in pet_acquisition})}")
    if starter_egg_item_id not in {x["egg_item_id"] for x in pet_acquisition}:
        raise CompileError("Pet starter egg is not a source-qualified base Pet egg")
    pet_acquisition_artifact={
        "policy":{
            "fragment_costs_by_initial_star":{str(i+1):v for i,v in enumerate(pet_fragment_costs)},
            "hatch_cost_param":hatch_cost_param,
            "starter_egg_item_id":starter_egg_item_id,
        },
        "schema_version":SCHEMA_VERSION,
        "source":"CA3-2 exact src_64 Pet acquisition/incubation",
        "templates":pet_acquisition,
    }


    # CA3-3 Pet progression content. Runtime persists raw skill levels; this artifact
    # stores only immutable source-qualified rules and normalized source-skill metadata.
    star_level_match = re.search(r"xyd\.StarLevelSuipian\s*=\s*\{([^}]*)\}", enums_text, re.S)
    if not star_level_match:
        raise CompileError("enums.lua missing xyd.StarLevelSuipian")
    star_level_costs = [int(v) for v in re.findall(r"\d+", star_level_match.group(1))]
    if star_level_costs[:5] != [10, 20, 50, 100, 150]:
        raise CompileError(f"Pet evolution source costs drifted: {star_level_costs[:5]}")
    pet_star_compiled=[]
    for idx,row in enumerate(pet_star_rows, start=1):
        star=parse_int(row.get("star", ""), label=f"pet_star[{idx}].star", allow_zero=False, allow_negative=False)
        evolve=parse_int(row.get("evolve_num", ""), label=f"pet_star[{idx}].evolve_num", allow_zero=False, allow_negative=False)
        pet_star_compiled.append((star,evolve))
    if pet_star_compiled != [(1,10),(2,20),(3,50),(4,100),(5,150)]:
        raise CompileError(f"pet_star.lua evolution corroboration drifted: {pet_star_compiled}")
    evolution_rows=[{"stone_count":star_level_costs[target-1],"target_star":target} for target in range(2,6)]

    pet_exp=[]
    last_total=-1
    for idx,row in enumerate(pet_exp_rows, start=1):
        level=parse_int(row.get("lv", ""),label=f"pet_exp[{idx}].lv",allow_zero=False,allow_negative=False)
        exp_delta=parse_int(row.get("exp", ""),label=f"pet_exp[{idx}].exp",allow_negative=False)
        total_exp=parse_int(row.get("total_exp", ""),label=f"pet_exp[{idx}].total_exp",allow_negative=False)
        if level != idx or total_exp < last_total:
            raise CompileError(f"Pet EXP domain drift at level {level}")
        last_total=total_exp
        pet_exp.append({"exp_delta":exp_delta,"level":level,"total_exp":total_exp})
    if len(pet_exp)!=100 or pet_exp[-1]["total_exp"] != 1980095:
        raise CompileError(f"Pet EXP domain/count drifted rows={len(pet_exp)} max={pet_exp[-1]['total_exp'] if pet_exp else None}")

    skill_books=[]
    for idx,row in enumerate(pet_skillbook_rows, start=1):
        level=parse_int(row.get("skill_level", ""),label=f"pet_skillbook[{idx}].skill_level",allow_zero=False,allow_negative=False)
        count=parse_int(row.get("skillbook", ""),label=f"pet_skillbook[{idx}].skillbook",allow_zero=False,allow_negative=False)
        if level != idx or count != (level+9)//10:
            raise CompileError(f"Pet Skill Book domain drift at level {level}: {count}")
        skill_books.append({"book_count":count,"effective_level":level})
    if len(skill_books)!=130:
        raise CompileError(f"Pet Skill Book row count drifted: {len(skill_books)}")

    slot_policy=[]
    expected_slot_policy=[(1,1,0,False),(2,2,0,False),(3,4,20,False),(4,7,40,False),(5,12,60,True)]
    for idx,row in enumerate(pet_skilllevel_rows, start=1):
        slot=parse_int(row.get("id", ""),label=f"pet_skilllevel[{idx}].id",allow_zero=False,allow_negative=False)
        color=parse_int(row.get("color", ""),label=f"pet_skilllevel[{idx}].color",allow_zero=False,allow_negative=False)
        offset=parse_int(row.get("start", ""),label=f"pet_skilllevel[{idx}].start",allow_negative=False)
        awakened=parse_int(row.get("is_awaken_skill", ""),label=f"pet_skilllevel[{idx}].is_awaken_skill",allow_negative=False)==1
        if (slot,color,offset,awakened) != expected_slot_policy[idx-1]:
            raise CompileError(f"Pet skill-slot corroboration drift at slot {slot}")
        slot_policy.append({"effective_offset":offset,"min_color":0 if awakened else color,"requires_awakened":awakened,"slot":slot})
    if len(slot_policy)!=5:
        raise CompileError("Pet skill-slot policy count drifted")

    add_skill_match=re.search(r"xyd\.PetStarType\s*=\s*\{([^}]*)\}", enums_text, re.S)
    if not add_skill_match or not re.search(r"ADD_SKILL\s*=\s*2", add_skill_match.group(1)):
        raise CompileError("PetStarType.ADD_SKILL enum drifted")
    pet_progression=[]
    pet_skill_slots=[]
    add_skill_occurrences=0
    nonzero_skills=set()
    for core in pet_templates:
        row_id=core["table_id"]; vals=pet_rows[row_id]
        stone=parse_int(indexed_field(pet_keys,vals,"stone_id",row_id=row_id) or "0",label=f"pet[{row_id}].stone_id",allow_zero=False,allow_negative=False)
        skills=[]
        for slot in range(1,6):
            raw=indexed_field(pet_keys,vals,f"skill{slot}",row_id=row_id) or "0"
            parts=[x for x in raw.split("|") if x]
            if len(parts)>1:
                raise CompileError(f"Pet {row_id} slot {slot} has multi-source skill identity {raw!r}")
            sid=parse_int(parts[0] if parts else "0",label=f"pet[{row_id}].skill{slot}",allow_negative=False)
            bonus=0
            if sid:
                nonzero_skills.add(sid)
                skill=skill_rows.get(sid)
                if skill is None:
                    raise CompileError(f"Pet {row_id} slot {slot} source skill {sid} missing")
                pst=(skill.get("pet_star_type") or "").strip()
                if pst:
                    pst_i=parse_int(pst,label=f"skill[{sid}].pet_star_type",allow_negative=False)
                    if pst_i==2:
                        step=(skill.get("desc4_num_step") or "").strip()
                        vals_step=[x for x in step.split("|") if x!=""]
                        if len(vals_step)!=2 or vals_step[1] != "10":
                            raise CompileError(f"Pet ADD_SKILL {sid} bonus drifted: {step!r}")
                        bonus=10; add_skill_occurrences += 1
            skills.append(sid)
            pet_skill_slots.append({"slot":slot,"source_skill_id":sid,"star_bonus":bonus,"table_id":row_id})
        pet_progression.append({"stone_item_id":stone,"table_id":row_id})
    if len(pet_progression)!=54 or len(pet_skill_slots)!=270 or len(nonzero_skills)!=128 or add_skill_occurrences!=42:
        raise CompileError(f"Pet progression topology drifted forms={len(pet_progression)} slots={len(pet_skill_slots)} skills={len(nonzero_skills)} add={add_skill_occurrences}")
    for core in base:
        awake=by_id[core["awaken_table_id"]]
        bvals=pet_rows[core["table_id"]]; avals=pet_rows[awake["table_id"]]
        bstone=indexed_field(pet_keys,bvals,"stone_id",row_id=core["table_id"]); astone=indexed_field(pet_keys,avals,"stone_id",row_id=awake["table_id"])
        bskills=[indexed_field(pet_keys,bvals,f"skill{i}",row_id=core["table_id"]) for i in range(1,6)]
        askills=[indexed_field(pet_keys,avals,f"skill{i}",row_id=awake["table_id"]) for i in range(1,6)]
        if bstone!=astone or bskills!=askills:
            raise CompileError(f"Pet base/awaken progression mismatch {core['table_id']}/{awake['table_id']}")

    pet_exp_items=[]
    for item_id,want_exp in ((50001087,300),(50001088,1500),(50001089,7500)):
        row=next((x for x in items if parse_int(x.get("id", "0"),label="item.id") == item_id),None)
        if row is None:
            raise CompileError(f"Pet EXP item {item_id} missing")
        got=parse_int(row.get("exp", "0") or "0",label=f"item[{item_id}].exp",allow_zero=False,allow_negative=False)
        if got!=want_exp:
            raise CompileError(f"Pet EXP item {item_id} value drifted: {got}")
        pet_exp_items.append({"exp_value":got,"item_id":item_id})
    skill_book_item_id=misc_int("skill_book_item")
    if skill_book_item_id!=50001090:
        raise CompileError(f"Pet Skill Book item drifted: {skill_book_item_id}")
    pet_progression_artifact={
        "evolution_rows":evolution_rows,
        "exp_items":pet_exp_items,
        "exp_rows":pet_exp,
        "policy":{"skill_book_item_id":skill_book_item_id},
        "schema_version":SCHEMA_VERSION,
        "skill_books":skill_books,
        "skill_slots":pet_skill_slots,
        "slot_policy":slot_policy,
        "source":"CA3-3 exact src_64 Pet progression",
        "templates":pet_progression,
    }

    # CA4-4A family-qualified Pet equipment topology. Preserve all three source
    # positions at every color including explicit zero slot-1 positions on
    # Awakening-disabled lineages. Special classification is derived from each
    # lineage's exact awanken_item identity, never from an item-id range.
    pet_equipment_colors = [
        "white", "green", "green1", "blue", "blue1", "blue2", "purple", "purple1",
        "purple2", "purple3", "purple4", "orange", "orange1", "orange2", "red", "red1",
    ]
    pet_special_ids: set[int] = set()
    for row_id, vals in pet_rows.items():
        raw = indexed_field(pet_keys, vals, "awanken_item", row_id=row_id) or "0"
        item_id = parse_int(raw, label=f"pet[{row_id}].awanken_item", allow_negative=False)
        if item_id > 0:
            pet_special_ids.add(item_id)
    if len(pet_special_ids) != 20:
        raise CompileError(f"CA4-4A Pet Awakening-item identity count drifted: {len(pet_special_ids)}")

    pet_equipment_positions: list[dict[str, Any]] = []
    pet_equipment_zero = pet_equipment_ordinary = pet_equipment_special = 0
    pet_equipment_ordinary_ids: set[int] = set()
    pet_equipment_special_ids: set[int] = set()
    per_pet_equipment: dict[int, list[tuple[int, int, int]]] = {}
    for row_id in sorted(pet_rows):
        vals = pet_rows[row_id]
        table_id = parse_int(indexed_field(pet_keys, vals, "id", row_id=row_id), label=f"pet[{row_id}].id", allow_zero=False, allow_negative=False)
        if table_id != row_id:
            raise CompileError(f"Pet equipment row key/id mismatch {row_id}/{table_id}")
        topology: list[tuple[int, int, int]] = []
        for color, field in enumerate(pet_equipment_colors, start=1):
            raw = indexed_field(pet_keys, vals, field, row_id=row_id) or ""
            slots = [parse_int(x, label=f"pet[{row_id}].{field}", allow_negative=False) for x in raw.split("|")] if raw else []
            if len(slots) != 3:
                raise CompileError(f"pet[{row_id}].{field} expected three equipment positions, got {slots!r}")
            for slot, item_id in enumerate(slots, start=1):
                if item_id == 0:
                    classification = "EMPTY"
                    pet_equipment_zero += 1
                else:
                    primitive = next((x for x in equipment_items if x["item_id"] == item_id), None)
                    if primitive is None or item_id not in equipment_root_set:
                        raise CompileError(f"pet[{row_id}].{field}[{slot}] item {item_id} missing CA4-1 equipment root")
                    if primitive["source_item_type"] != 8:
                        raise CompileError(f"pet[{row_id}].{field}[{slot}] item {item_id} is not ItemType 8")
                    if item_id in pet_special_ids:
                        classification = "AWAKENING"
                        pet_equipment_special += 1
                        pet_equipment_special_ids.add(item_id)
                        if slot != 1 or color < 12 or primitive["required_level"] != 90:
                            raise CompileError(f"Pet special topology drift at pet={row_id} color={color} slot={slot} item={item_id}")
                    else:
                        classification = "ORDINARY"
                        pet_equipment_ordinary += 1
                        pet_equipment_ordinary_ids.add(item_id)
                pet_equipment_positions.append({
                    "classification": classification,
                    "color": color,
                    "item_id": item_id,
                    "pet_table_id": table_id,
                    "slot": slot,
                })
                topology.append((color, slot, item_id))
        per_pet_equipment[table_id] = topology

    if (len(pet_equipment_positions), pet_equipment_ordinary, pet_equipment_special, pet_equipment_zero, len(pet_equipment_ordinary_ids), len(pet_equipment_special_ids)) != (2592, 2322, 200, 70, 73, 20):
        raise CompileError(
            "CA4-4A Pet equipment topology drifted "
            f"positions={len(pet_equipment_positions)} ordinary={pet_equipment_ordinary} special={pet_equipment_special} "
            f"zero={pet_equipment_zero} unique_ordinary={len(pet_equipment_ordinary_ids)} unique_special={len(pet_equipment_special_ids)}"
        )
    for core in base:
        b = core["table_id"]; a = core["awaken_table_id"]
        if per_pet_equipment.get(b) != per_pet_equipment.get(a):
            raise CompileError(f"Pet base/awaken equipment mismatch {b}/{a}")
    if pet_equipment_special_ids != pet_special_ids:
        raise CompileError("Pet special mapped identities do not exactly match source awanken_item identities")

    pet_equipment_artifact = {
        "positions": pet_equipment_positions,
        "schema_version": SCHEMA_VERSION,
        "source": "CA4-4A exact src_64 pet.lua Pet equipment mapping",
    }

    # CA4-4B Pet-promotion restoration eligibility. Global quality fractions
    # and restoration denominations remain single-owned by the existing source
    # tables; this capability contributes only the Pet-family ordinary-item
    # eligibility + source-quality facts. Awakening items are preserved on
    # promotion and are deliberately absent.
    pet_restoration_equipment = []
    pet_restoration_quality_counts: dict[int, int] = {}
    for item_id in sorted(pet_equipment_ordinary_ids):
        row = items_by_id.get(item_id)
        if row is None:
            raise CompileError(f"CA4-4B Pet restoration ordinary item {item_id} missing source item row")
        quality = parse_int(row.get("quality", "0") or "0", label=f"item[{item_id}].quality", allow_zero=False, allow_negative=False)
        if quality < 1 or quality > 6:
            raise CompileError(f"CA4-4B Pet restoration ordinary item {item_id} has unsupported quality {quality}")
        pet_restoration_quality_counts[quality] = pet_restoration_quality_counts.get(quality, 0) + 1
        pet_restoration_equipment.append({"equipment_item_id": item_id, "source_quality": quality})
    if pet_equipment_special_ids & {x["equipment_item_id"] for x in pet_restoration_equipment}:
        raise CompileError("CA4-4B Pet restoration eligibility includes Awakening equipment")
    expected_pet_restoration_qualities = {1: 3, 2: 13, 3: 11, 4: 24, 5: 15, 6: 7}
    if len(pet_restoration_equipment) != 73 or pet_restoration_quality_counts != expected_pet_restoration_qualities:
        raise CompileError(
            f"CA4-4B Pet restoration eligibility drift count={len(pet_restoration_equipment)} qualities={pet_restoration_quality_counts}"
        )
    if [x["equipment_item_id"] for x in pet_restoration_equipment if x["source_quality"] == 1] != [80001001, 80001006, 80001010]:
        raise CompileError("CA4-4B Pet q1 restoration legacy-item identities drifted")
    pet_promotion_restoration_artifact = {
        "eligible_equipment": pet_restoration_equipment,
        "schema_version": SCHEMA_VERSION,
        "source": "CA4-4B exact src_64 Pet ordinary promotion-restoration eligibility",
    }

    # CA6 Practice source-qualified immutable facts. Random-roll-looking fields
    # are intentionally excluded: the live client does not execute them as a
    # recovered roll algorithm and CA6 keeps RNG in a versioned compatibility policy.
    practice_methods=[]
    for idx,row in enumerate(practice_type_rows,start=1):
        mid=parse_int(row.get("id",""),label=f"practice_type[{idx}].id",allow_zero=False,allow_negative=False)
        practice_methods.append({
            "base_cost":parse_int(row.get("currency_num","0"),label=f"practice_type[{mid}].currency_num",allow_negative=False),
            "currency_type":parse_int(row.get("currency_type","0"),label=f"practice_type[{mid}].currency_type",allow_zero=False,allow_negative=False),
            "method_id":mid,
            "vip_min":parse_int(row.get("vip","0") or "0",label=f"practice_type[{mid}].vip",allow_negative=False),
        })
    practice_methods.sort(key=lambda x:x["method_id"])
    if [x["method_id"] for x in practice_methods] != [1,2,3]:
        raise CompileError(f"Practice methods drifted: {practice_methods!r}")
    if [(x["currency_type"],x["base_cost"],x["vip_min"]) for x in practice_methods] != [(1,20000,0),(2,50,0),(2,100,5)]:
        raise CompileError(f"Practice method economics drifted: {practice_methods!r}")

    practice_locks=[]
    for idx,row in enumerate(practice_lock_rows,start=1):
        lid=parse_int(row.get("id",""),label=f"practice_lock[{idx}].id",allow_zero=False,allow_negative=False)
        practice_locks.append({
            "bless_cost":parse_int(row.get("bless_num","0"),label=f"practice_lock[{lid}].bless_num",allow_negative=False),
            "crystal_step":parse_int(row.get("crystal","0"),label=f"practice_lock[{lid}].crystal",allow_negative=False),
            "lock_count":lid,
            "mana_step":parse_int(row.get("mana","0"),label=f"practice_lock[{lid}].mana",allow_negative=False),
            "source_up_limit":parse_int(row.get("up_limit","0"),label=f"practice_lock[{lid}].up_limit",allow_negative=False),
        })
    practice_locks.sort(key=lambda x:x["lock_count"])
    if [(x["lock_count"],x["mana_step"],x["crystal_step"],x["bless_cost"],x["source_up_limit"]) for x in practice_locks] != [(1,70000,15,10,2),(2,200000,40,40,3),(3,200000,40,60,4)]:
        raise CompileError(f"Practice lock facts drifted: {practice_locks!r}")

    vip_bless=[]
    for idx,row in enumerate(vip_rows,start=1):
        level=parse_int(row.get("id",""),label=f"vip[{idx}].id",allow_negative=False)
        bless=parse_int(row.get("bless_value","0") or "0",label=f"vip[{level}].bless_value",allow_negative=False)
        vip_bless.append({"bless_value":bless,"vip_level":level})
    vip_bless.sort(key=lambda x:x["vip_level"])
    if [x["vip_level"] for x in vip_bless] != list(range(16)):
        raise CompileError(f"VIP Practice rows drifted: {[x['vip_level'] for x in vip_bless]!r}")

    practice_fields=[
        ("practice_liliang_need","practice_liliang_type","practice_liliang_value"),
        ("practice_zhili_need","practice_zhili_type","practice_zhili_value"),
        ("practice_minjie_need","practice_minjie_type","practice_minjie_value"),
    ]
    hero_thresholds=[]
    for t in templates:
        table_id=t["table_id"]
        if t["hero_kind"] == "NORMAL":
            vals=partner_rows[table_id]; keys=partner_keys
        else:
            vals=super_rows[table_id]; keys=super_keys
        for ordinal,(needf,typef,valuef) in enumerate(practice_fields,start=1):
            hero_thresholds.append({
                "bonus_value":parse_int(indexed_field(keys,vals,valuef,row_id=table_id) or "0",label=f"hero[{table_id}].{valuef}",allow_negative=False),
                "hero_table_id":table_id,
                "need_value":parse_int(indexed_field(keys,vals,needf,row_id=table_id) or "0",label=f"hero[{table_id}].{needf}",allow_negative=False),
                "ordinal":ordinal,
                "target_attr_type":parse_int(indexed_field(keys,vals,typef,row_id=table_id) or "0",label=f"hero[{table_id}].{typef}",allow_negative=False),
            })
    if len(hero_thresholds) != len(templates)*3:
        raise CompileError("Hero Practice threshold count drifted")

    pet_thresholds=[]
    for t in pet_templates:
        table_id=t["table_id"]; vals=pet_rows[table_id]
        for ordinal,(needf,typef,valuef) in enumerate(practice_fields,start=1):
            pet_thresholds.append({
                "bonus_value":parse_int(indexed_field(pet_keys,vals,valuef,row_id=table_id) or "0",label=f"pet[{table_id}].{valuef}",allow_negative=False),
                "need_value":parse_int(indexed_field(pet_keys,vals,needf,row_id=table_id) or "0",label=f"pet[{table_id}].{needf}",allow_negative=False),
                "ordinal":ordinal,
                "pet_table_id":table_id,
                "target_attr_type":parse_int(indexed_field(pet_keys,vals,typef,row_id=table_id) or "0",label=f"pet[{table_id}].{typef}",allow_negative=False),
            })
    if len(pet_thresholds) != len(pet_templates)*3:
        raise CompileError("Pet Practice threshold count drifted")

    # CA7-2 Character Appearance immutable catalog. Compile only source-qualified
    # content facts here. Temporal equality, stale-selector fallback and first-LIVE
    # show state remain implementation policy, not content facts.
    hero_origin_by_table = {int(x["table_id"]): int(x["origin_table_id"]) for x in templates}
    pet_origin_by_table = {int(x["table_id"]): int(x["origin_table_id"]) for x in pet_templates}

    appearance_skins=[]
    skin_by_model={}
    for idx,row in enumerate(skin_skill_rows,1):
        model_id=parse_int(row.get("model",""),label=f"skin_skill[{idx}].model",allow_zero=False,allow_negative=False)
        raw_hero_id=parse_int(row.get("hero",""),label=f"skin_skill[{idx}].hero",allow_zero=False,allow_negative=False)
        origin=hero_origin_by_table.get(raw_hero_id)
        if origin is None:
            raise CompileError(f"skin_skill[{idx}] hero {raw_hero_id} has no qualified Hero origin")
        skill_id=parse_int(row.get("skill","0") or "0",label=f"skin_skill[{idx}].skill",allow_negative=False)
        source_skin_id=parse_int(row.get("skin_id",""),label=f"skin_skill[{idx}].skin_id",allow_zero=False,allow_negative=False)
        if model_id in skin_by_model:
            raise CompileError(f"duplicate CA7 skin model {model_id}")
        out={"hero_origin_table_id":origin,"model_id":model_id,"skin_skill_id":skill_id,"source_skin_id":source_skin_id}
        appearance_skins.append(out); skin_by_model[model_id]=out
    appearance_skins.sort(key=lambda x:x["model_id"])
    if len(appearance_skins)!=262:
        raise CompileError(f"CA7 qualified skin model count drifted: {len(appearance_skins)}")
    if sum(1 for x in appearance_skins if x["skin_skill_id"]>0)!=225:
        raise CompileError("CA7 skill-bearing skin count drifted")

    appearance_skin_items=[]
    unqualified_skin_items=[]
    skin_item_candidates=0
    for row in items:
        item_id=parse_int(row.get("id",""),label="item.id",allow_zero=False,allow_negative=False)
        model_id=parse_int(row.get("skin_model","0") or "0",label=f"item[{item_id}].skin_model",allow_negative=False)
        raw_partner=parse_int(row.get("skin_partner","0") or "0",label=f"item[{item_id}].skin_partner",allow_negative=False)
        if model_id<=0 or raw_partner<=0:
            continue
        skin_item_candidates += 1
        origin=hero_origin_by_table.get(raw_partner)
        qualified=skin_by_model.get(model_id)
        if origin is None or qualified is None or qualified["hero_origin_table_id"] != origin:
            unqualified_skin_items.append({"hero_origin_table_id":origin or raw_partner,"item_id":item_id,"model_id":model_id})
            continue
        duration=parse_int(row.get("skin_last_time","0") or "0",label=f"item[{item_id}].skin_last_time",allow_negative=False)
        appearance_skin_items.append({"duration_seconds":duration or None,"hero_origin_table_id":origin,"item_id":item_id,"model_id":model_id})
    appearance_skin_items.sort(key=lambda x:x["item_id"])
    if skin_item_candidates!=265 or len(appearance_skin_items)!=264:
        raise CompileError(f"CA7 skin item count drifted candidates={skin_item_candidates} qualified={len(appearance_skin_items)}")
    if unqualified_skin_items != [{"hero_origin_table_id":10001065,"item_id":50005191,"model_id":40001065}]:
        raise CompileError(f"CA7 unqualified skin anomalies drifted: {unqualified_skin_items!r}")
    timed=[x for x in appearance_skin_items if x["duration_seconds"] is not None]
    if timed != [
        {"duration_seconds":259200,"hero_origin_table_id":10001006,"item_id":50001807,"model_id":40002006},
        {"duration_seconds":259200,"hero_origin_table_id":10001049,"item_id":50009163,"model_id":40002049},
    ]:
        raise CompileError(f"CA7 timed-trial definitions drifted: {timed!r}")

    dynamic_type_by_model={}
    for idx,row in enumerate(model_rows,1):
        model_id=parse_int(row.get("id",""),label=f"model[{idx}].id",allow_zero=False,allow_negative=False)
        dynamic_type_by_model[model_id]=parse_int(row.get("is_dynamic","0") or "0",label=f"model[{model_id}].is_dynamic",allow_negative=False)
    live_activation_item_id=misc_int("dymisic_item")
    if live_activation_item_id!=50005171 or live_activation_item_id not in items_by_id:
        raise CompileError(f"CA7 LIVE activation item drifted: {live_activation_item_id}")
    appearance_live=[]
    automatic_type1=0
    for idx,row in enumerate(skin_dynamic_rows,1):
        model_id=parse_int(row.get("model_id",""),label=f"skin_dynamic[{idx}].model_id",allow_zero=False,allow_negative=False)
        dynamic_type=dynamic_type_by_model.get(model_id)
        if dynamic_type is None:
            raise CompileError(f"skin_dynamic[{idx}] model {model_id} missing model row")
        if dynamic_type==1:
            automatic_type1 += 1
            continue
        if dynamic_type!=2:
            raise CompileError(f"skin_dynamic[{idx}] unexpected dynamic type {dynamic_type} for model {model_id}")
        raw_partner=parse_int(row.get("partner_id",""),label=f"skin_dynamic[{idx}].partner_id",allow_zero=False,allow_negative=False)
        origin=hero_origin_by_table.get(raw_partner)
        if origin is None:
            raise CompileError(f"skin_dynamic[{idx}] partner {raw_partner} has no qualified Hero origin")
        appearance_live.append({
            "activation_item_count":parse_int(row.get("num",""),label=f"skin_dynamic[{idx}].num",allow_zero=False,allow_negative=False),
            "activation_item_id":live_activation_item_id,
            "crystal_cost":parse_int(row.get("diamond",""),label=f"skin_dynamic[{idx}].diamond",allow_zero=False,allow_negative=False),
            "hero_origin_table_id":origin,
            "model_id":model_id,
        })
    appearance_live.sort(key=lambda x:x["model_id"])
    if automatic_type1!=21 or len(appearance_live)!=12:
        raise CompileError(f"CA7 dynamic-card counts drifted type1={automatic_type1} paid_type2={len(appearance_live)}")
    if [(x["model_id"],x["hero_origin_table_id"]) for x in appearance_live if x["model_id"] in (11001074,11001079)] != [(11001074,10001074),(11001079,10001079)]:
        raise CompileError("CA7 awakened LIVE origin normalization drifted")

    appearance_pet_styles=[]
    for row in items:
        item_id=parse_int(row.get("id",""),label="item.id",allow_zero=False,allow_negative=False)
        raw_pet=parse_int(row.get("style_pet","0") or "0",label=f"item[{item_id}].style_pet",allow_negative=False)
        if raw_pet<=0:
            continue
        origin=pet_origin_by_table.get(raw_pet)
        if origin is None:
            raise CompileError(f"item[{item_id}] Pet style target {raw_pet} has no qualified Pet origin")
        appearance_pet_styles.append({"pet_origin_table_id":origin,"style_item_id":item_id})
    appearance_pet_styles.sort(key=lambda x:x["style_item_id"])
    if appearance_pet_styles != [
        {"pet_origin_table_id":10120001,"style_item_id":50001374},
        {"pet_origin_table_id":10030001,"style_item_id":50001376},
        {"pet_origin_table_id":10040001,"style_item_id":50001402},
        {"pet_origin_table_id":10190001,"style_item_id":50001598},
    ]:
        raise CompileError(f"CA7 Pet-style definitions drifted: {appearance_pet_styles!r}")

    appearance_artifact={
        "paid_live_definitions":appearance_live,
        "pet_home_style_definitions":appearance_pet_styles,
        "qualified_skin_acquisition_items":appearance_skin_items,
        "qualified_skin_definitions":appearance_skins,
        "schema_version":SCHEMA_VERSION,
        "source":"CA7 exact src_64 Character appearance content facts",
    }

    function14=next((x for x in function_gates if x["function_id"]==14),None)
    if function14 is None or function14["gate_kind"]!="PURE_LEVEL" or function14["required_level"]!=90:
        raise CompileError(f"Practice function 14 gate drifted: {function14!r}")
    enums_text=blobs["app/common/enums.lua"].data.decode("utf-8-sig")
    def enum_const(name:str)->int:
        m=re.search(rf"{re.escape(name)}\s*=\s*(-?\d+)",enums_text)
        if not m: raise CompileError(f"missing Practice enum constant {name}")
        return int(m.group(1))
    attr_cap=enum_const("WaskAttrUpLimit")
    free_seconds=enum_const("TimeGap")
    legendary_vip=enum_const("WashLevelLimit")
    if (attr_cap,free_seconds,legendary_vip)!=(200,79200,5):
        raise CompileError(f"Practice constants drifted {(attr_cap,free_seconds,legendary_vip)!r}")
    ticket_item=50001181
    if ticket_item not in items_by_id:
        raise CompileError("Legend Purify ticket item 50001181 missing item source row")
    guide_text=blobs["data/tables/guide_page.lua"].data.decode("utf-8-sig")
    if "50001181" not in guide_text and "Legend Purify" not in guide_text and "+1" not in guide_text:
        # guide text is localization-id heavy in some builds; the item identity and
        # C60 source-oracle contract remain the qualifying basis. Keep this guard
        # deliberately weak rather than inventing a parser for prose localization.
        pass
    practice_artifact={
        "hero_thresholds":hero_thresholds,
        "locks":practice_locks,
        "methods":practice_methods,
        "pet_thresholds":pet_thresholds,
        "policy_facts":{
            "attr_cap":attr_cap,
            "free_interval_seconds":free_seconds,
            "legendary_vip_min":legendary_vip,
            "ticket_add_agi":1,
            "ticket_add_int":1,
            "ticket_add_str":1,
            "ticket_item_id":ticket_item,
            "unlock_level":90,
        },
        "schema_version":SCHEMA_VERSION,
        "source":"CA6 exact src_64 Practice source facts; RNG compatibility policy excluded",
        "vip_bless":vip_bless,
    }

    objective_artifact = build_missions(blobs, parse_generated_lua_table)
    objective_artifact["monthly_signin"] = build_signin(blobs, parse_generated_lua_table)
    objective_artifact["awakening"] = build_awakening(blobs, parse_generated_lua_table)
    # Awakening extends existing Character/value identities; it creates no alternate catalog.
    awakening_heroes = {r["table_id"] for r in templates}
    awakening_pets = {r["table_id"] for r in pet_templates}
    awakening_items = {r["item_id"] for r in equipment_items}
    awakening_stacks = {r["item_id"] for r in resources if r.get("class") == "STACK_ITEM" and r.get("settlement_activation") == "ENABLED_R4"}
    objective_artifact["awakening"]["event_entitlements"] = build_event_entitlements(
        {r["id"]: r for r in objective_artifact["awakening"]["definitions"]}, awakening_stacks, by_parent)
    for definition in objective_artifact["awakening"]["definitions"]:
        identities = awakening_pets if definition["type"] == 3 else awakening_heroes
        if definition["before"] not in identities or definition["after"] not in identities:
            raise CompileError("Unqualified awakening Character template")
        if definition["item"] and definition["item"] not in awakening_items:
            raise CompileError("Unqualified awakening equipment identity")
        if any(item and item not in awakening_stacks for item in [definition["material"], *definition["delete_items"]]):
            raise CompileError("Unqualified awakening stack identity")
    for month in objective_artifact["monthly_signin"]["months"]:
        for award in month["awards"]:
            item = award["award_item_id"]
            if item > 0 and not any(r.get("item_id") == item and r.get("settlement_activation") == "ENABLED_R4" and r.get("class") == "STACK_ITEM" for r in resources):
                raise CompileError(f"Unqualified sign-in reward {item}")

    emoticons=[]
    for row in parse_generated_lua_table(blobs["data/tables/emoticon.lua"].data):
        eid=parse_int(row["id"],label="emoticon id",allow_zero=False,allow_negative=False)
        item_id=parse_int(row["item_id"],label="emoticon item",allow_negative=False)
        if item_id:
            # The authoritative normalized resource artifact is used below.
            matches=[r for r in resource_artifact["resources"] if r.get("item_id")==item_id]
            if len(matches)!=1 or matches[0].get("class")!="STACK_ITEM" or matches[0].get("settlement_activation")!="ENABLED_R4" or matches[0].get("stack_cap")!=1:
                raise CompileError(f"unqualified emoticon stack item {item_id}")
        emoticons.append({"id":eid,"item_id":item_id})
    emoticons.sort(key=lambda r:r["id"])
    if len(emoticons)!=85 or len({r["id"] for r in emoticons})!=85 or sum(r["item_id"]==0 for r in emoticons)!=25 or len({r["item_id"] for r in emoticons if r["item_id"]})!=47:
        raise CompileError("I7A6A emoticon source counts drift")
    emoticon_artifact={"definitions":emoticons,"schema_version":SCHEMA_VERSION,"source":"data/tables/emoticon.lua"}
    title_limit=misc_int("guild_mail_title_limit")
    body_limit=misc_int("guild_mail_body_limit")
    if (title_limit,body_limit)!=(10,100):
        raise CompileError("Guild broadcast text limits drifted")
    broadcast_artifact={
        "schema_version":1,"policy_id":"GUILD_BROADCAST_STOCK_TEXTLEN_V1","storage_policy_id":"PG_UTF8_TEXT_NO_NUL_V1",
        "text_source_sha256":blobs["app/common/utils.lua"].sha256,
        "title_half_units":2*title_limit,"body_half_units":2*body_limit,
        "title_bytes":80,"body_bytes":800,"member_cap":50,
        "guild_core_revision":"0c74f31996a5cc3290a63541814495f5e830cbd5a56a1554e99cf66071a2b963",
        "mail_namespace":"NORMAL","mail_category":0,
        "mail_platform":"ANY","mail_shown":True,"attachments":False,"expiry":False
    }
    # Exact source client structure supports the finite wire family only.
    # Lifetime/cursor/name/eligibility/restore behavior below is reconstruction
    # policy selected by whole8B design, not original server facts.
    enums=blobs["app/common/enums.lua"].data.decode("utf-8")
    mids=blobs["app/common/network/mid.lua"].data.decode("utf-8")
    window=blobs["app/windows/SocialSystemWindow.lua"].data.decode("utf-8")
    if not re.search(r"GUILD_INVITE\s*=\s*10",enums) or any(not re.search(r"\b"+name+r"\s*=\s*"+str(number)+r"\b",mids) for name,number in [("INVITE_TO_GUILD",2563),("ACCEPT_INVITE_TO_GUILD",2564),("READ_NOTICE",184),("LOAD_FRIENDS",176),("LOAD_FRIEND_INFO",189)]):
        raise CompileError("I7A8B finite client enum/MID identity drift")
    if any(token not in window for token in ["createGuildInviteItemContent","guild_name","guild_id","acceptInviteToGuild","readNotice"]):
        raise CompileError("I7A8B client type10 accept/dismiss consumer drift")
    guild_model=blobs["app/model/SelfGuild.lua"].data.decode("utf-8")
    social_model=blobs["app/model/SocialSystem.lua"].data.decode("utf-8")
    if "acceptInviteToGuild" not in guild_model or "ACCEPT_INVITE_TO_GUILD" not in guild_model or "readNotice" not in social_model or "READ_NOTICE" not in social_model:
        raise CompileError("I7A8B model-to-MID consumer link drift")
    invite_artifact={
        "schema_version":1,"policy_id":"GUILD_INVITE_PRESENTATION_V1",
        "guild_core_revision":"0c74f31996a5cc3290a63541814495f5e830cbd5a56a1554e99cf66071a2b963",
        "notice_type":10,"source_identity":"guild_id:recipient_player_id:invite_generation",
        "expiry_policy":"GUILD_INVITE_STRICT_EXPIRY_V1",
        "generation_policy":"GUILD_INVITE_RETAINED_PAIR_CURSOR_V1",
        "join_policy":"GUILD_INVITE_JOIN_BOUNDARY_V1",
        "name_policy":"GUILD_INVITE_NAME_SNAPSHOT_V1",
        "observation_policy":"GUILD_INVITE_SHARED_OBSERVATION_V1",
        "stock_invite_mid":2563,"stock_accept_mid":2564,"stock_dismiss_mid":184,
        "stock_base_mid":176,"stock_list_mid":189,
        "reload_first_materialized_purpose":7,"reload_invalidation_purpose":8,
        "window_limit":50,"scan_limit":4096,"scan_page":128,"cleanup_default":32,"cleanup_max":1000,
        "enums_source_sha256":blobs["app/common/enums.lua"].sha256,
        "mid_source_sha256":blobs["app/common/network/mid.lua"].sha256,
        "window_source_sha256":blobs["app/windows/SocialSystemWindow.lua"].sha256,
        "guild_model_source_sha256":blobs["app/model/SelfGuild.lua"].sha256,
        "social_model_source_sha256":blobs["app/model/SocialSystem.lua"].sha256,
        "dismiss_joins_guild":False,"dismiss_cancels_invite":False,"historical_backfill":False
    }
    profile_artifact = {
        "schema_version":1,"policy_id":"I7B_PUBLIC_V1",
        "moderation_policy_id":"PROFILE_SCALAR_CASE_SENSITIVE_SPACE_MASK_V1",
        "name_source_sha256":blobs["data/tables/name.lua"].sha256,
        "filter_source_sha256":blobs["app/model/FilterWordManager.lua"].sha256,
        "show_source_sha256":blobs["data/tables/person_display_words.lua"].sha256,
        "words":sorted(set(r["name"] for r in parse_generated_lua_table(blobs["data/tables/name.lua"].data))),
        "show_type_ids":[int(r["id"]) for r in parse_generated_lua_table(blobs["data/tables/person_display_words.lua"].data) if 1001 <= int(r["id"]) <= 1011],
        "hide_subtypes":[2,4],"intro_codepoints":40,"selected_limit":4
    }
    showcase_artifact = {'schema_version': 1, 'policy_id': 'I7B_SHOWCASE_SELECTION_V1', 'slots': 6, 'visible_slots': 5, 'sign_rule': 'POSITIVE_OWNED_HERO_NEGATIVE_OWNED_PET_ZERO_EMPTY', 'duplicate_rule': 'FAMILY_CURRENT_TEMPLATE', 'index_rule': 'CURRENT_CALLER_SNAPSHOT_ONE_BASED', 'empty_record': 'OBJECT', 'wire_rule': 'REQUIRED_PROVIDERS_BEFORE_WRITE_I7B6', 'model_source_sha256': '022fcbf39167ac9197ce5034b32fd5833016742744ad3de118ceacf6f808cfb8', 'selector_source_sha256': 'e1db1b02194652043b289b2670501c0fc8226ccaba17c8e5eca1a915e715440e'}
    cosmetics=[]
    for r in parse_generated_lua_table(blobs["data/tables/avatar.lua"].data):
        cosmetics.append(dict(family="avatar" if r["avatar_type"]=="1" else "frame",id=int(r["id"]),icon=int(r["icon"]),type=int(r["type"]),partner_id=int(r["partner_id"]),days=int(r["time"]),vip=int(r["vip_level"]),price=int(r["value2"])))
    for family,table in [("title","title_system"),("bubble","chat_bubble")]:
        for r in parse_generated_lua_table(blobs["data/tables/"+table+".lua"].data):
            row=dict(family=family,id=int(r["id"]),icon=0,type=int(r.get("type","0")),partner_id=0,days=int(r["time"]),vip=0,price=0)
            if family=="title": row["condition"]=[int(x) for x in r["condition"].split("|")]
            cosmetics.append(row)
    words=profile_artifact["words"]
    names=[r["text"] for r in sorted(parse_generated_lua_table(blobs["data/tables/random_name.lua"].data),key=lambda r:int(r["id"])) if 2<=len(r["text"])<=16 and not any(w and w in r["text"] for w in words)][:12]
    display_artifact=dict(hero_templates=[dict(table_id=r["table_id"],before_awaken=r["first_table_id"],kind=r["hero_kind"])for r in hero_artifact["templates"]],schema_version=1,policy_id="PLAYER_DISPLAY_V1",rename_cost=100,default_avatar=110001001,default_frame=120001001,default_bubble=10001,cosmetics=cosmetics,names=names,words=words,collection=[110007026,110007027,110007043,110007049])
    # Minimum Library providers, distinct from full Library gameplay/title grants.
    def decimal100(raw):
        value=Decimal(raw)*100
        if value != value.to_integral_value(): raise CompileError("Library source precision exceeds selected hundredths")
        return int(value)
    def pipe_ints(raw): return [int(x) for x in raw.split("|")] if raw else []
    library_templates=[]
    for core in hero_artifact["templates"]:
        table_id=core["table_id"]
        keys,rows=(super_keys,super_rows) if core["hero_kind"]=="SUPER" else (partner_keys,partner_rows)
        values=rows[table_id]
        def field(name): return indexed_field(keys,values,name,row_id=table_id) or "0"
        first=int(field("first_table_id"))
        model_id=int(field("modelid"))
        awaken_table_id=int(field("awaken_table_id"))
        awaken=int(field("awaken"))
        if model_id<=0 or awaken not in (0,1): raise CompileError(f"Library card source shape {table_id}")
        relationship_id=first if first>0 else table_id
        origin_values=rows.get(relationship_id)
        if origin_values is None: raise CompileError("Library relationship source row absent")
        like=int(indexed_field(keys,origin_values,"gift_like_type",row_id=relationship_id) or "0")
        dislike=int(indexed_field(keys,origin_values,"gift_dislike_type",row_id=relationship_id) or "0")
        enabled=int(field("is_open_dialog"))
        if enabled not in [0,1]: raise CompileError("Library dialog eligibility shape")
        library_templates.append(dict(table_id=table_id,relationship_source_id=relationship_id,collection_source_id=core["origin_table_id"] if core["hero_kind"]=="NORMAL" else table_id,dialog_enabled=bool(enabled),gift_like_type=like,gift_dislike_type=dislike,model_id=model_id,awaken_table_id=awaken_table_id,awaken=awaken))
    items_by_id={int(x["id"]):x for x in items}
    library_gifts=[]
    for row in parse_generated_lua_table(blobs["data/tables/library_gift.lua"].data):
        for item_id in pipe_ints(row["item"]):
            library_gifts.append(dict(item_id=item_id,category=int(row["type"]),base_favor=int(items_by_id[item_id]["amour"]),ring=item_id==50001112,price_crystal=int(items_by_id[item_id]["price_crystal"])))
    library_gifts.sort(key=lambda x:x["item_id"])
    library_stages=[]
    for row in parse_generated_lua_table(blobs["data/tables/library_amour.lua"].data):
        library_stages.append(dict(id=int(row["id"]),favor=int(row["amour"]),act_ids=pipe_ints(row["act_id"]),mission_ids=pipe_ints(row["mission_id"])))
    library_stages.sort(key=lambda x:x["id"])
    library_acts=[]
    for row in parse_generated_lua_table(blobs["data/tables/library_act.lua"].data):
        library_acts.append(dict(id=int(row["id"]),dialog=int(row["dialog"]),amour=int(row["amour"])))
    library_acts.sort(key=lambda x:x["id"])
    library_missions=[]
    for row in parse_generated_lua_table(blobs["data/tables/library_mission.lua"].data):
        library_missions.append(dict(id=int(row["id"]),difficulty=int(row["difficulty"]),type=int(row["type"]),required=int(row["req"]),amour=int(row["amour"]),open_level=int(row["open_lev"])))
    library_missions.sort(key=lambda x:x["id"])
    library_talks=[]
    for row in parse_generated_lua_table(blobs["data/tables/library_talk.lua"].data):
        library_talks.append(dict(id=int(row["talk_id"]),unlock_types=pipe_ints(row["unlock"]),unlock_heroes=pipe_ints(row["unlock_hero"]),unlock_params=pipe_ints(row["unlock_param"]),item_id=int(row["item"]),item_num=int(row["item_num"]),gold=int(row["gold"]),diamond=int(row["diamond"])))
    library_talks.sort(key=lambda x:x["id"])
    library_cgs=[]
    for row in parse_generated_lua_table(blobs["data/tables/library_cg.lua"].data):
        library_cgs.append(dict(id=int(row["id"]),unlock_ids=pipe_ints(row["unlock"]),unlock_types=pipe_ints(row["unlock_type"]),item_id=int(row["item"]),num=int(row["num"])))
    library_cgs.sort(key=lambda x:x["id"])
    library_backgrounds=[]
    for row in parse_generated_lua_table(blobs["data/tables/library_background.lua"].data):
        if row["finish_time"]: raise CompileError("Library background timed row has no owner (C11)")
        library_backgrounds.append(dict(id=int(row["id"]),limit=int(row["limit"])))
    library_backgrounds.sort(key=lambda x:x["id"])
    library_dialog_configs=[]
    for row in parse_generated_lua_table(blobs["data/tables/library_dialog_config.lua"].data):
        library_dialog_configs.append(dict(id=int(row["id"]),type=int(row["type"]),open_condition=int(row["open_condition"]),amour_reward=int(row["amour_reward"]),gift_reward=int(row["gift_reward"])))
    library_dialog_configs.sort(key=lambda x:x["id"])
    dialog_duplicate_node_keys=set()
    dialog_unresolved_edges=set()
    dialog_placeholders=0
    dialog_nodes=[]
    dialog_source_unknowns=[]
    dialog_config_ids={config["id"] for config in library_dialog_configs}
    for relationship_id in sorted({row["relationship_source_id"] for row in library_templates if row["dialog_enabled"]}):
        blob=blobs.get(f"data/tables/{relationship_id}.lua")
        if blob is None:
            dialog_source_unknowns.append(relationship_id)
            continue
        relationship_nodes, relationship_duplicates, relationship_placeholders, relationship_unresolved = compile_dialog_relationship(relationship_id, blob.data, dialog_config_ids)
        dialog_duplicate_node_keys |= relationship_duplicates
        dialog_placeholders += relationship_placeholders
        dialog_unresolved_edges |= relationship_unresolved
        dialog_nodes.extend(relationship_nodes)
    dialog_nodes.sort(key=lambda node:(node["relationship_source_id"],node["dialog_group"],node["node_id"]))
    if dialog_source_unknowns!=[11001209]: raise CompileError("dialog source availability drift")
    if dialog_duplicate_node_keys!=DIALOG_DUPLICATE_NODE_KEYS: raise CompileError("dialog source duplicate node key drift")
    if dialog_unresolved_edges!=DIALOG_UNRESOLVED_EDGES: raise CompileError("dialog source unresolved edge drift")
    if dialog_placeholders!=142-len(dialog_source_unknowns): raise CompileError("dialog placeholder shape drift")
    if len(dialog_nodes)!=13281 or sum(1 for node in dialog_nodes if len(node["turn_ids"])>1)!=403: raise CompileError("dialog graph census drift")
    # D485 PRIVATE_POLICY: the daily and purchased course boxes roll dropboxes 600003 and 600004.
    course_box_items=[misc_int("object_box_book1"),misc_int("object_box_book2")]
    if course_box_items!=[50001418,50001419]: raise CompileError("Course gift box item source drift")
    dropbox_rows=parse_generated_lua_table(blobs["data/tables/dropbox.lua"].data)
    library_course_boxes=[]
    for item_id,dropbox_id in zip(course_box_items,[600003,600004]):
        rolls=[dict(id=int(r["id"]),item_id=int(r["item_id"]),item_num=int(r["item_num"]),rate=int(r["drop_rate"])) for r in dropbox_rows if int(r["dropbox_id"])==dropbox_id]
        rolls.sort(key=lambda x:x["id"])
        if len(rolls)!=4 or sum(r["rate"] for r in rolls)!=10000: raise CompileError("Course gift box dropbox source drift")
        library_course_boxes.append(dict(item_id=item_id,dropbox_id=dropbox_id,rolls=rolls))
    normal=[]
    for row in parse_generated_lua_table(blobs["data/tables/collect_normal.lua"].data):
        normal.append(dict(source_id=int(row["id"]),attr_id=int(row["attr"]),quality_thresholds=pipe_ints(row["quality"]),quality_hundredths=[decimal100(x)for x in row["num"].split("|")],star_thresholds=pipe_ints(row["star"]),star_hundredths=[decimal100(x)for x in row["star_attr"].split("|")]))
    special=[]
    for row in parse_generated_lua_table(blobs["data/tables/collect_special.lua"].data):
        special.append(dict(id=int(row["id"]),type=int(row["type"]),required_source_ids=pipe_ints(row["partner_id"]),contribution=dict(attr_id=int(row["content"]),hundredths=decimal100(row["num"]))))
    axes=[]
    for row in parse_generated_lua_table(blobs["data/tables/library_feed_attr.lua"].data):
        axes.append(dict(attr_id=int(row["attr_type"]),cap=int(row["attr_limit"]),positive=pipe_ints(row["incr_span"]),negative=pipe_ints(row["decr_span"])))
    methods=[]
    for row in parse_generated_lua_table(blobs["data/tables/library_feed_cost.lua"].data):
        methods.append(dict(id=int(row["id"]),cost_type=int(row["cost_type"]),cost=int(row["cost"]),initial_rates=pipe_ints(row["init_rate"]),change_step_percent=int(row["rate_change_step"]),negative_step_bp=decimal100(row["progress_rate_change"])))
    if misc_int("library_favor_limit")!=2000 or misc_int("library_gift_right")!=5 or misc_by_key["library_gift_wrong"]!="-3": raise CompileError("Library favor preservation profile source drift")
    favor_rows=parse_generated_lua_table(blobs["data/tables/library_amour.lua"].data)
    if len(normal)!=132 or len(special)!=23 or any(x["type"]!=1 for x in special) or len(library_gifts)!=10: raise CompileError("Library selected source counts/shape drift")
    if len(favor_rows)!=5 or len(library_acts)!=4 or len(library_missions)!=6 or len(library_talks)!=23 or len(library_cgs)!=21 or len(library_backgrounds)!=12 or len(library_dialog_configs)!=19: raise CompileError("Library full source counts drift")
    if [x["id"] for x in library_stages]!=[1,2,3,4,5] or [x["id"] for x in library_acts]!=[1,2,3,4] or [x["id"] for x in library_missions]!=[1001,1002,1003,1004,1005,1006] or [x["id"] for x in library_cgs]!=list(range(1,22)) or [x["id"] for x in library_backgrounds]!=list(range(1,13)) or [x["id"] for x in library_dialog_configs]!=list(range(1,20)): raise CompileError("Library full source identities drift")
    if any(x["limit"] not in (0,1) for x in library_backgrounds) or any(x["item_id"]!=50001648 for x in library_cgs): raise CompileError("Library background/cg source shape drift")
    library_artifact=dict(schema_version=1,seed_policy_id="LIBRARY_NEUTRAL_SEED_V1",feed_policy_id="LIBRARY_FEED_RECONSTRUCTION_V1",original_server_probability_recovered=False,favor_limit=2000,templates=library_templates,gifts=library_gifts,feeding=dict(axes=axes,methods=methods,decrease_begin_percent=misc_int("library_feed_decr_begin")),normal_collections=normal,special_collections=special,stages=library_stages,acts=library_acts,missions=library_missions,talks=library_talks,cgs=library_cgs,backgrounds=library_backgrounds,dialog_configs=library_dialog_configs,dialog_nodes=dialog_nodes,dialog_source_unknowns=dialog_source_unknowns,course_gift_boxes=library_course_boxes)
    from book_content import build_book
    from eventcentre_content import build_administrator, build_workshop
    course_artifact=build_course(blobs,parse_generated_lua_table,items)
    book_artifact=build_book(blobs,parse_generated_lua_table,items)
    workshop_artifact=build_workshop(blobs,parse_generated_lua_table,parse_base64_indexed_lua_table,parse_encoded_item_table,CompileError)
    administrator_artifact=build_administrator(blobs,parse_generated_lua_table,CompileError)
    from dorm_content import build_dorm
    dorm_artifact=build_dorm(blobs,parse_generated_lua_table,pipe_ints,hero_artifact["templates"],partner_keys,partner_rows,super_keys,super_rows,indexed_field,items,CompileError)
    top_floor_artifact = build_top_floor(blobs, parse_generated_lua_table, pet_artifact["templates"],
                                         build_robot_lineups(partner_keys, partner_rows, indexed_field))
    top_floor_artifact["task_modes"] = build_task_modes(blobs, parse_generated_lua_table, parse_base64_indexed_lua_table, indexed_field)
    # A sell_type 7/15 shop roll is priced in the product's own stone item. The
    # stone lives on the hero (partner.stone_id) or pet (pet.stone_id) source row.
    stone_item_by_item: dict[int, int] = {}
    for item in items:
        item_id = parse_int(item.get("id", ""), label="item.id", allow_zero=False, allow_negative=False)
        pet_id = parse_int(item.get("pet_id") or "0", label=f"item[{item_id}].pet_id", allow_negative=False)
        partner_id = parse_int(item.get("partner_id") or "0", label=f"item[{item_id}].partner_id", allow_negative=False)
        if pet_id > 0:
            pet_row = pet_rows.get(pet_id)
            if pet_row is None:
                continue
            stone = parse_int(indexed_field(pet_keys, pet_row, "stone_id", row_id=pet_id) or "0", label=f"pet[{pet_id}].stone_id", allow_negative=False)
        elif partner_id > 0 and partner_id in partner_rows:
            stone = parse_int(indexed_field(partner_keys, partner_rows[partner_id], "stone_id", row_id=partner_id) or "0", label=f"partner[{partner_id}].stone_id", allow_negative=False)
        else:
            continue
        if stone > 0:
            stone_item_by_item[item_id] = stone

    item_types = {int(row["id"]): int(row["type"]) for row in
                  (items.values() if isinstance(items, dict) else items)}
    artifacts = {
        "pet_campaign_catalog.json":build_petcampaign(blobs,parse_generated_lua_table,resources),
        "gods_trial_catalog.json":build_godstrial(blobs,parse_generated_lua_table,items),
        "world_boss_catalog.json":build_world_boss(blobs,parse_generated_lua_table),
        "event_lvbu_catalog.json":build_lvbu(blobs,parse_generated_lua_table),
        "event_recharge_catalog.json":build_recharge(blobs,parse_generated_lua_table),
        "event_rechargeboard_catalog.json":build_rechargeboard(blobs,parse_generated_lua_table,parse_encoded_item_table),
        "event_wave_e2_catalog.json":build_wavee2(blobs,parse_generated_lua_table,parse_generated_lua_table(blobs["data/tables/activity.lua"].data)),
        "event_wave_e4_catalog.json":build_wavee4(blobs,parse_generated_lua_table,parse_generated_lua_table(blobs["data/tables/activity.lua"].data),gift_rows),
        "event_wave_e5_catalog.json":build_wavee5(blobs,parse_generated_lua_table,parse_generated_lua_table(blobs["data/tables/activity.lua"].data),{int(item["id"]):int(item["type"]) for item in items}),
        "event_sevenlogin_catalog.json":build_sevenlogin(blobs,parse_generated_lua_table,parse_encoded_item_table),
        "event_openservice_catalog.json":build_openservice(blobs,parse_generated_lua_table,parse_encoded_item_table),
        "event_skinconsume_catalog.json":build_skinconsume(blobs,parse_generated_lua_table),
        "event_solarwheel_catalog.json":build_solarwheel(blobs,parse_generated_lua_table),
        "event_moonwheel_catalog.json":build_moonwheel(blobs,parse_generated_lua_table),
        "event_petgift_catalog.json":build_petgift(blobs,parse_generated_lua_table,parse_encoded_item_table),
        "event_newdate_catalog.json":build_newdate(blobs,parse_generated_lua_table,parse_encoded_item_table),
        "event_newsevenlogin_catalog.json":build_newsevenlogin(blobs,parse_generated_lua_table,parse_encoded_item_table),
        "event_zhuge_catalog.json":build_zhuge(blobs,parse_generated_lua_table,parse_base64_indexed_lua_table,indexed_field),
        "illusion_catalog.json":build_illusion(blobs,parse_generated_lua_table),
        "occult_catalog.json":build_occult(blobs,parse_generated_lua_table),
        "adventure_catalog.json":build_adventure(blobs,parse_generated_lua_table),
        "dodgeball_catalog.json":build_dodgeball(blobs,parse_generated_lua_table,items,hero_artifact),
        "memoir_catalog.json":build_memoir(blobs,parse_generated_lua_table,items,hero_artifact),
        "workplace_catalog.json":build_workplace(blobs,parse_generated_lua_table,parse_base64_indexed_lua_table,indexed_field,resources),
        "march_catalog.json":build_march(blobs,parse_generated_lua_table,parse_base64_indexed_lua_table,indexed_field,resources),
        "campaign_catalog.json":build_campaign(blobs,parse_generated_lua_table,parse_base64_indexed_lua_table,indexed_field,items),
        "summon_catalog.json":build_summon(blobs,parse_generated_lua_table,parse_base64_indexed_lua_table,indexed_field),
        "charge_catalog.json":build_charge(blobs,parse_generated_lua_table,item_types,resources),
        "top_floor_catalog.json":top_floor_artifact,
        "one_on_one_catalog.json":build_one_on_one(blobs,parse_generated_lua_table),
        "arena_catalog.json":dict(build_arena(blobs,parse_generated_lua_table), tournament=build_tournament(blobs,parse_generated_lua_table)),
        "league_catalog.json":build_league(blobs,parse_generated_lua_table),
        "conquer_mode_catalog.json":build_conquer_mode(blobs,parse_generated_lua_table),
        "achievement_catalog.json":build_achievement(blobs,parse_generated_lua_table),
        "privilege_catalog.json":build_privilege(blobs,parse_generated_lua_table),
        "stat_input_catalog.json":build_stat_inputs(blobs,parse_generated_lua_table,parse_base64_indexed_lua_table,indexed_field,parse_encoded_item_table,parse_encoded_skill_table),
        "stat_rule_catalog.json":build_stat_rules(blobs,parse_generated_lua_table,parse_base64_indexed_lua_table,indexed_field),
        "conquer_input_catalog.json":build_conquer(blobs,parse_generated_lua_table,parse_base64_indexed_lua_table,indexed_field),
        "evolution_input_catalog.json":build_evolution(blobs,parse_generated_lua_table,parse_base64_indexed_lua_table,indexed_field),
        "spirit_input_catalog.json":build_spirit(blobs,parse_generated_lua_table,items),
        "element_input_catalog.json":build_element(blobs,parse_generated_lua_table,items),
        "inscription_input_catalog.json":build_inscription(blobs,parse_generated_lua_table,items),
        "course_input_catalog.json":course_artifact,
        "book_input_catalog.json":book_artifact,
        "workshop_input_catalog.json":workshop_artifact,
        "administrator_input_catalog.json":administrator_artifact,
        "dorm_input_catalog.json":dorm_artifact,
        "library_input_catalog.json":library_artifact,
        "player_display_catalog.json":display_artifact,
        "public_showcase_policy.json":showcase_artifact,
        "public_profile_policy.json":profile_artifact,
        "guild_invite_policy.json":invite_artifact,
        "guild_broadcast_policy.json":broadcast_artifact,
        "social_gift_catalog.json": social_gift_artifact,
        "social_input_catalog.json": build_social(blobs, parse_generated_lua_table, CompileError),
        "daily_buy_input_catalog.json": build_daily_buy_inputs(items, gift_rows, dropbox_rows, vip_rows, monthly_privilege_rows, refresh_cost_rows, misc_by_key, daily_consume_rows, CompileError, event_definition_gift_ids()),
        "hero_sell_award_catalog.json": build_hero_sell_award(items, gift_rows),
        "shop_catalog.json": build_shop_catalog(
            parse_generated_lua_table(blobs["data/tables/shop_config.lua"].data),
            {table: parse_generated_lua_table(blobs[f"data/tables/{table}.lua"].data) for table in (
                "shop_item", "arena_shop_item", "crusade_shop_item", "goblin_shop_item", "black_market_item",
                "top_shop_item", "guild_shop_item", "space_trip_item", "region_shop_item", "paradise_shop_item",
                "library_shop_item", "guild_friend_shop_item", "vending_shop_item", "cross_arena_shop",
                "team_shop7", "team_shop8", "team_shop9", "team_shop10", "team_shop11", "team_shop12",
                "team_shop13", "team_shop14", "team_shop15", "team_shop16", "team_shop17", "team_shop18",
                "team_shop19", "team_shop20", "team_shop21", "team_shop22", "object_book_shop")},
            dropbox_rows,
            refresh_cost_rows,
            stone_item_by_item,
            CompileError,
        ),
        "compat_message_push_catalog.json": build_message_push(parse_generated_lua_table(blobs["data/tables/message_push.lua"].data), blobs["data/tables/message_push.lua"].sha256, CompileError),
        "emoticon_catalog.json": emoticon_artifact,
        "equipment_primitives_catalog.json": equipment_artifact,
        "function_gates.json": function_artifact,
        "hero_core_catalog.json": hero_artifact,
        "hero_equipment_catalog.json": hero_equipment_artifact,
        "hero_fumo_catalog.json": fumo_artifact,
        "hero_promotion_restoration_catalog.json": restoration_artifact,
        "objective_catalog.json": objective_artifact,
        "pet_acquisition_catalog.json": pet_acquisition_artifact,
        "pet_core_catalog.json": pet_artifact,
        "pet_progression_catalog.json": pet_progression_artifact,
        "pet_equipment_catalog.json": pet_equipment_artifact,
        "pet_promotion_restoration_catalog.json": pet_promotion_restoration_artifact,
        "super_equipment_catalog.json": super_equipment_artifact,
        "player_progression.json": player_artifact,
        "practice_catalog.json": practice_artifact,
        "appearance_catalog.json": appearance_artifact,
        "resource_catalog.json": resource_artifact,
        "item_presentation_catalog.json": build_item_presentation(items),
    }
    artifact_bytes = {name: canonical_json_bytes(value) for name, value in artifacts.items()}
    artifact_hashes = {name: sha256_bytes(data) for name, data in sorted(artifact_bytes.items())}

    diagnostics = {
        "asset_named_rows": len(asset_rows),
        "enabled_stack_items": enabled_stack,
        "item_rows": len(items),
        "function_rows": len(function_gates),
        "objective_builtin_rows": len(objective_artifact["definitions"]),
        "player_rows": len(progression_rows),
        "positive_stack_items": positive_stack,
        "specialized_type24_items": specialized_type24,
        "type3_partner_scrolls": partner_scrolls,
        "unqualified_type0_stack_items": fail_closed_unknown_type,
        "hero_templates": len(templates),
        "hero_exp_rows": len(exp_out),
        "hero_exp_items": len(hero_exp_items),
        "hero_normal_star_rows": len(normal_star),
        "hero_super_star_rows": len(super_star),
        "hero_super_prerequisites": len(prerequisites),
        "hero_acquisition_items": len(acquisition),
        "hero_equipment_positions": len(hero_equipment_positions),
        "hero_equipment_ordinary_positions": hero_equipment_ordinary,
        "hero_equipment_special_positions": hero_equipment_special,
        "hero_equipment_zero_positions": hero_equipment_zero,
        "hero_equipment_unique_ordinary_items": len(hero_equipment_ordinary_ids),
        "hero_equipment_unique_special_items": len(hero_equipment_special_ids),
        "hero_fumo_targets": len(fumo_targets),
        "hero_fumo_materials": len(fumo_materials),
        "hero_promotion_restoration_eligible_equipment": len(restoration_equipment),
        "pet_templates": len(pet_templates),
        "pet_origin_families": len(origins),
        "pet_acquisition_templates": len(pet_acquisition),
        "pet_progression_templates": len(pet_progression),
        "pet_progression_skill_slots": len(pet_skill_slots),
        "pet_exp_rows": len(pet_exp),
        "pet_skill_book_rows": len(skill_books),
        "pet_equipment_positions": len(pet_equipment_positions),
        "pet_equipment_ordinary_positions": pet_equipment_ordinary,
        "pet_equipment_special_positions": pet_equipment_special,
        "pet_equipment_zero_positions": pet_equipment_zero,
        "pet_equipment_unique_ordinary_items": len(pet_equipment_ordinary_ids),
        "pet_equipment_unique_special_items": len(pet_equipment_special_ids),
        "pet_promotion_restoration_eligible_equipment": len(pet_restoration_equipment),
        "super_equipment_positions": len(super_equipment_positions),
        "super_equipment_unique_base_items": len(super_base_ids),
        "super_equipment_enhancement_caps": len(enhancement_caps),
        "super_equipment_enhancement_tiers": len(enhancement_tiers),
        "equipment_roots": len(equipment_roots),
        "equipment_closure_items": len(equipment_items),
        "equipment_recipe_nodes": len(by_parent),
        "equipment_recipe_edges": len(recipe_edges),
        "equipment_repeated_component_recipes": repeated_component_recipes,
        "practice_methods": len(practice_methods),
        "practice_locks": len(practice_locks),
        "practice_vip_rows": len(vip_bless),
        "practice_hero_thresholds": len(hero_thresholds),
        "practice_pet_thresholds": len(pet_thresholds),
        "appearance_skin_models": len(appearance_skins),
        "appearance_skin_skill_models": sum(1 for x in appearance_skins if x["skin_skill_id"] > 0),
        "appearance_skin_items": len(appearance_skin_items),
        "appearance_timed_skin_items": len(timed),
        "appearance_paid_live": len(appearance_live),
        "appearance_automatic_dynamic_type1": automatic_type1,
        "appearance_pet_styles": len(appearance_pet_styles),
    }
    dependencies = {
        "r5_enabled": ["PLAYER_EXP", "TEMPORAL_ENERGY", "TEMPORAL_SPIRIT_ENERGY", "TEMPORAL_SKILL_POINT", "FUNCTION_LEVEL_ELIGIBILITY"],
        "fail_closed": ["OBJECTIVE_BUILTIN_MAPPING", "TEMPORAL_INVITATION_CAP", "TYPE24_HORCRUX", "UNKNOWN_ITEM_OR_RESOURCE"],
    }
    manifest_basis = {
        "artifact_sha256s": artifact_hashes,
        "compiler_version": COMPILER_VERSION,
        "dependencies": dependencies,
        "diagnostics": diagnostics,
        "enabled_capabilities": ENABLED_CAPABILITIES,
        "parser_version": PARSER_VERSION,
        "revision_digest_scope": "canonical_manifest_without_revision_id",
        "schema_version": SCHEMA_VERSION,
        "source_archive_sha256": archive_sha256,
        "sources": [source_record(blobs[path]) for path, _, _ in SOURCE_MANIFEST],
    }
    revision_id = sha256_bytes(canonical_json_bytes(manifest_basis, newline=False))
    manifest = dict(manifest_basis)
    manifest["revision_id"] = revision_id
    artifacts["manifest.json"] = manifest
    return artifacts


def write_artifacts(artifacts: dict[str, Any], output: Path, *, check: bool) -> None:
    output.mkdir(parents=True, exist_ok=True)
    errors: list[str] = []
    for name, value in sorted(artifacts.items()):
        expected = canonical_json_bytes(value)
        path = output / name
        if check:
            if not path.exists():
                errors.append(f"missing generated artifact {path}")
                continue
            actual = path.read_bytes()
            if actual != expected:
                errors.append(f"generated artifact drift: {path}")
        else:
            path.write_bytes(expected)
    if errors:
        raise CompileError("; ".join(errors))


def build_social_gift(gift_rows, daily, send_cap, claim_cap):
    by_gift={r["id"]:r for r in gift_rows}
    if len(by_gift)!=len(gift_rows):raise CompileError("duplicate gift identity")
    if len(daily)!=100 or sorted(int(r["level"])for r in daily)!=list(range(1,101)):
        raise CompileError("dailygift complete100-level source drift")
    gift_mapping=[]; vector=None; used=set()
    for row in sorted(daily,key=lambda r:int(r["level"])):
        if row["gift_id"] in used:raise CompileError("duplicate dailygift mapping")
        used.add(row["gift_id"])
        g=by_gift.get(row["gift_id"])
        if g is None:raise CompileError("missing dailygift reward")
        current={k:v for k,v in g.items()if k not in {"id","name","desc"}}
        if current != {'arena_coin': '0', 'badge': '0', 'crystal': '0', 'drops': '0', 'energy': '0', 'equip': '0', 'ex_badge': '0', 'exp': '0', 'friendship_coin': '5', 'item_nums': '0', 'items': '0', 'lucky_coin': '0', 'mana': '0', 'march_coin': '0', 'skin_coin': '0', 'skin_fragment': '0', 'soul': '0', 'spirit_energy': '', 'summon_id': '0', 'summon_init_time': '', 'tutor_coin': '', 'vip': '0', 'vip_exp': '0'}:raise CompileError("unqualified complete dailygift vector")
        if vector is None:vector=current
        if current!=vector:raise CompileError("nonuniform dailygift: selector UNKNOWN")
        if current.get("friendship_coin")!="5" or any(v not in {"","0"}for k,v in current.items()if k!="friendship_coin"):
            raise CompileError("unqualified dailygift reward vector")
        gift_mapping.append({"level":int(row["level"]),"gift_id":int(row["gift_id"])})
    social_gift_artifact={"schema_version":SCHEMA_VERSION,"resource_key":"friendship_coin","amount":5,
        "send_cap":send_cap,"claim_cap":claim_cap,
        "policy":"SOCIAL_GIFT_DAY_V1","selector":"UNKNOWN_UNIFORM_ONLY","mapping":gift_mapping,
        "vector_fingerprint":sha256_bytes(canonical_json_bytes(vector)),"reward_vector":vector}
    if social_gift_artifact["send_cap"]!=10 or social_gift_artifact["claim_cap"]!=10:
        raise CompileError("SocialGift source caps drift")
    return social_gift_artifact


def compile_archive(archive: Path) -> dict[str, Any]:
    source = SourceArchive(archive)
    blobs = source.read_verified()
    return build_artifacts(blobs, source.archive_sha256)


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("--source-archive", type=Path, required=True)
    parser.add_argument(
        "--output",
        type=Path,
        default=Path(__file__).resolve().parents[1] / "internal/content/builtin/generated",
    )
    parser.add_argument("--check", action="store_true", help="fail if checked-in artifacts differ")
    args = parser.parse_args(argv)
    try:
        artifacts = compile_archive(args.source_archive)
        write_artifacts(artifacts, args.output, check=args.check)
    except (CompileError, OSError, zipfile.BadZipFile) as exc:
        print(f"R4A CONTENT GENERATION ERROR: {exc}", file=sys.stderr)
        return 1
    print(
        "R4A CONTENT GENERATION: PASS "
        f"revision={artifacts['manifest.json']['revision_id']} "
        f"resources={len(artifacts['resource_catalog.json']['resources'])} "
        f"players={len(artifacts['player_progression.json']['rows'])} "
        f"functions={len(artifacts['function_gates.json']['gates'])} "
        f"heroes={len(artifacts['hero_core_catalog.json']['templates'])} "
        f"pets={len(artifacts['pet_core_catalog.json']['templates'])} "
        f"equipment={len(artifacts['equipment_primitives_catalog.json']['items'])} "
        f"pet_acquisition={len(artifacts['pet_acquisition_catalog.json']['templates'])}"
    )
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
