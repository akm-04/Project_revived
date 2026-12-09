//go:build postgres

package main

import (
	"context"
	"errors"
	"gxb.local/backend/v2/internal/adapters/postgres/arenastore"
	"gxb.local/backend/v2/internal/adapters/postgres/commerceprivilegestore"
	"gxb.local/backend/v2/internal/adapters/postgres/dailyconsumestore"
	"gxb.local/backend/v2/internal/adapters/postgres/dailyresetstore"
	"gxb.local/backend/v2/internal/adapters/postgres/leaguestore"
	apparena "gxb.local/backend/v2/internal/application/arena"
	appauction "gxb.local/backend/v2/internal/application/auction"
	appawakeningbattle "gxb.local/backend/v2/internal/application/awakeningbattle"
	appleague "gxb.local/backend/v2/internal/application/championsleague"
	appclientlog "gxb.local/backend/v2/internal/application/clientlog"
	"gxb.local/backend/v2/internal/application/commerceprivilege"
	"gxb.local/backend/v2/internal/application/dailyconsume"
	"gxb.local/backend/v2/internal/application/dailyreset"
	apponeonone "gxb.local/backend/v2/internal/application/oneonone"
	"gxb.local/backend/v2/internal/application/operator"
	"gxb.local/backend/v2/internal/application/operatorcatalog"
	"gxb.local/backend/v2/internal/application/operatorgrant"
	"gxb.local/backend/v2/internal/application/playerdata"
	"gxb.local/backend/v2/internal/application/playerdisplay"
	apptopfloor "gxb.local/backend/v2/internal/application/topfloor"
	apptopfloortuning "gxb.local/backend/v2/internal/application/topfloortuning"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"syscall"
	"time"

	"gxb.local/backend/v2/internal/adapters/benchchannel"
	"gxb.local/backend/v2/internal/adapters/combatreference"
	"gxb.local/backend/v2/internal/adapters/combatresolver"
	"gxb.local/backend/v2/internal/adapters/generaldmbindings"
	"gxb.local/backend/v2/internal/adapters/guildcampaigncontent"
	"gxb.local/backend/v2/internal/adapters/guildpolicybridge"
	"gxb.local/backend/v2/internal/adapters/guildviewread"
	"gxb.local/backend/v2/internal/adapters/operatorapi"
	opcatalogsource "gxb.local/backend/v2/internal/adapters/operatorcatalog"
	"gxb.local/backend/v2/internal/adapters/postgres"
	"gxb.local/backend/v2/internal/adapters/postgres/achievementstore"
	"gxb.local/backend/v2/internal/adapters/postgres/activitystore"
	"gxb.local/backend/v2/internal/adapters/postgres/adventurestore"
	"gxb.local/backend/v2/internal/adapters/postgres/auditstore"
	"gxb.local/backend/v2/internal/adapters/postgres/bookstore"
	"gxb.local/backend/v2/internal/adapters/postgres/campaigndropstore"
	"gxb.local/backend/v2/internal/adapters/postgres/campaignstore"
	"gxb.local/backend/v2/internal/adapters/postgres/characterbirth"
	"gxb.local/backend/v2/internal/adapters/postgres/characterstore"
	"gxb.local/backend/v2/internal/adapters/postgres/clientlogstore"
	"gxb.local/backend/v2/internal/adapters/postgres/combatstore"
	"gxb.local/backend/v2/internal/adapters/postgres/compatstore"
	"gxb.local/backend/v2/internal/adapters/postgres/conquerstore"
	"gxb.local/backend/v2/internal/adapters/postgres/contentstore"
	"gxb.local/backend/v2/internal/adapters/postgres/coursestore"
	"gxb.local/backend/v2/internal/adapters/postgres/dormstore"
	"gxb.local/backend/v2/internal/adapters/postgres/elementstore"
	"gxb.local/backend/v2/internal/adapters/postgres/eventcentrestore"
	"gxb.local/backend/v2/internal/adapters/postgres/eventstore"
	"gxb.local/backend/v2/internal/adapters/postgres/frienddmstore"
	"gxb.local/backend/v2/internal/adapters/postgres/generaldmstore"
	"gxb.local/backend/v2/internal/adapters/postgres/gmquestionstore"
	"gxb.local/backend/v2/internal/adapters/postgres/godstrialstore"
	"gxb.local/backend/v2/internal/adapters/postgres/guildprojection"
	"gxb.local/backend/v2/internal/adapters/postgres/guildstore"
	"gxb.local/backend/v2/internal/adapters/postgres/heroforceread"
	"gxb.local/backend/v2/internal/adapters/postgres/herorecommendstore"
	"gxb.local/backend/v2/internal/adapters/postgres/i4store"
	"gxb.local/backend/v2/internal/adapters/postgres/i5store"
	"gxb.local/backend/v2/internal/adapters/postgres/identitystore"
	"gxb.local/backend/v2/internal/adapters/postgres/illusionstore"
	"gxb.local/backend/v2/internal/adapters/postgres/inscriptionstore"
	"gxb.local/backend/v2/internal/adapters/postgres/itemsenergystore"
	"gxb.local/backend/v2/internal/adapters/postgres/kernelstore"
	"gxb.local/backend/v2/internal/adapters/postgres/libraryforumstore"
	"gxb.local/backend/v2/internal/adapters/postgres/librarystore"
	"gxb.local/backend/v2/internal/adapters/postgres/marchstore"
	"gxb.local/backend/v2/internal/adapters/postgres/memoirstore"
	"gxb.local/backend/v2/internal/adapters/postgres/mentorstore"
	"gxb.local/backend/v2/internal/adapters/postgres/occultstore"
	"gxb.local/backend/v2/internal/adapters/postgres/oneononestore"
	"gxb.local/backend/v2/internal/adapters/postgres/operatorstore"
	"gxb.local/backend/v2/internal/adapters/postgres/otastore"
	"gxb.local/backend/v2/internal/adapters/postgres/petcampaignstore"
	"gxb.local/backend/v2/internal/adapters/postgres/playerdatastore"
	"gxb.local/backend/v2/internal/adapters/postgres/presencestore"
	"gxb.local/backend/v2/internal/adapters/postgres/publicationstore"
	"gxb.local/backend/v2/internal/adapters/postgres/rankingstore"
	"gxb.local/backend/v2/internal/adapters/postgres/restorestore"
	"gxb.local/backend/v2/internal/adapters/postgres/retentionstore"
	"gxb.local/backend/v2/internal/adapters/postgres/sharedroomstore"
	"gxb.local/backend/v2/internal/adapters/postgres/shopstore"
	"gxb.local/backend/v2/internal/adapters/postgres/skinshopstore"
	"gxb.local/backend/v2/internal/adapters/postgres/socialexchangestore"
	"gxb.local/backend/v2/internal/adapters/postgres/socialgiftstore"
	"gxb.local/backend/v2/internal/adapters/postgres/socialinboxstore"
	"gxb.local/backend/v2/internal/adapters/postgres/socialinvitestore"
	"gxb.local/backend/v2/internal/adapters/postgres/socialrecallstore"
	"gxb.local/backend/v2/internal/adapters/postgres/socialrelationstore"
	"gxb.local/backend/v2/internal/adapters/postgres/spiritstore"
	"gxb.local/backend/v2/internal/adapters/postgres/summonstore"
	"gxb.local/backend/v2/internal/adapters/postgres/topfloorstore"
	"gxb.local/backend/v2/internal/adapters/postgres/undeliveredstore"
	"gxb.local/backend/v2/internal/adapters/postgres/worldbossstore"
	"gxb.local/backend/v2/internal/adapters/publicpresentation"
	"gxb.local/backend/v2/internal/adapters/sdkapi"
	"gxb.local/backend/v2/internal/adapters/socialpresentation"
	"gxb.local/backend/v2/internal/adapters/stockruntime"
	appachievement "gxb.local/backend/v2/internal/application/achievement"
	appactivity "gxb.local/backend/v2/internal/application/activitydirectory"
	appadventure "gxb.local/backend/v2/internal/application/adventure"
	appbook "gxb.local/backend/v2/internal/application/bookskill"
	appboot "gxb.local/backend/v2/internal/application/bootstrap"
	appcampaign "gxb.local/backend/v2/internal/application/campaign"
	appcampaigndrop "gxb.local/backend/v2/internal/application/campaigndrop"
	"gxb.local/backend/v2/internal/application/characterasset"
	apphero "gxb.local/backend/v2/internal/application/characterhero"
	apppet "gxb.local/backend/v2/internal/application/characterpet"
	apppractice "gxb.local/backend/v2/internal/application/characterpractice"
	appsavedpreset "gxb.local/backend/v2/internal/application/charactersavedpreset"
	appcombat "gxb.local/backend/v2/internal/application/combat"
	appcompat "gxb.local/backend/v2/internal/application/compat"
	appconquer "gxb.local/backend/v2/internal/application/conquerschool"
	appcourse "gxb.local/backend/v2/internal/application/course"
	appdir "gxb.local/backend/v2/internal/application/directorysync"
	appdorm "gxb.local/backend/v2/internal/application/dormhouse"
	appelement "gxb.local/backend/v2/internal/application/elementequipment"
	appeventcentre "gxb.local/backend/v2/internal/application/eventcentre"
	appevents "gxb.local/backend/v2/internal/application/events"
	appeventsacademymarket "gxb.local/backend/v2/internal/application/events/academymarket"
	appeventsanniversarygacha "gxb.local/backend/v2/internal/application/events/anniversarygacha"
	appeventscardmatch "gxb.local/backend/v2/internal/application/events/cardmatch"
	appeventsflipgift "gxb.local/backend/v2/internal/application/events/flipgift"
	appeventsgrowthfund "gxb.local/backend/v2/internal/application/events/growthfund"
	appeventsiappacks "gxb.local/backend/v2/internal/application/events/iappacks"
	appeventskitelogin "gxb.local/backend/v2/internal/application/events/kitelogin"
	appeventslvbu "gxb.local/backend/v2/internal/application/events/lvbu"
	appeventsmonthcard "gxb.local/backend/v2/internal/application/events/monthcard"
	appeventsmonthgift "gxb.local/backend/v2/internal/application/events/monthgift"
	appeventsmoonwheel "gxb.local/backend/v2/internal/application/events/moonwheel"
	appeventsnewdate "gxb.local/backend/v2/internal/application/events/newdate"
	appeventsnewopenservice "gxb.local/backend/v2/internal/application/events/newopenservice"
	appeventsnewsevenlogin "gxb.local/backend/v2/internal/application/events/newsevenlogin"
	appeventsonlinegift "gxb.local/backend/v2/internal/application/events/onlinegift"
	appeventspetgift "gxb.local/backend/v2/internal/application/events/petgift"
	appeventspointexchange "gxb.local/backend/v2/internal/application/events/pointexchange"
	appeventsrecharge "gxb.local/backend/v2/internal/application/events/recharge"
	appeventsrechargeboard "gxb.local/backend/v2/internal/application/events/rechargeboard"
	appeventsrunbuilder "gxb.local/backend/v2/internal/application/events/runbuilder"
	appeventssecretshop "gxb.local/backend/v2/internal/application/events/secretshop"
	appeventssevenlogin "gxb.local/backend/v2/internal/application/events/sevenlogin"
	appeventsskinconsume "gxb.local/backend/v2/internal/application/events/skinconsume"
	appeventssmallmonthcard "gxb.local/backend/v2/internal/application/events/smallmonthcard"
	appeventssolarwheel "gxb.local/backend/v2/internal/application/events/solarwheel"
	appeventsstoneexchange "gxb.local/backend/v2/internal/application/events/stoneexchange"
	appeventsvipweekly "gxb.local/backend/v2/internal/application/events/vipweekly"
	appeventswavee10a "gxb.local/backend/v2/internal/application/events/wavee10a"
	appeventswavee10b "gxb.local/backend/v2/internal/application/events/wavee10b"
	appeventswavee10c "gxb.local/backend/v2/internal/application/events/wavee10c"
	appeventswavee10d "gxb.local/backend/v2/internal/application/events/wavee10d"
	appeventswavee10e "gxb.local/backend/v2/internal/application/events/wavee10e"
	appeventswavee10f "gxb.local/backend/v2/internal/application/events/wavee10f"
	appeventswavee10g "gxb.local/backend/v2/internal/application/events/wavee10g"
	appeventswavee10h "gxb.local/backend/v2/internal/application/events/wavee10h"
	appeventswavee11b "gxb.local/backend/v2/internal/application/events/wavee11b"
	appeventswavee11c "gxb.local/backend/v2/internal/application/events/wavee11c"
	appeventswavee11d "gxb.local/backend/v2/internal/application/events/wavee11d"
	appeventswavee11e "gxb.local/backend/v2/internal/application/events/wavee11e"
	appeventswavee11f "gxb.local/backend/v2/internal/application/events/wavee11f"
	appeventswavee11g "gxb.local/backend/v2/internal/application/events/wavee11g"
	appeventswavee11h "gxb.local/backend/v2/internal/application/events/wavee11h"
	appeventswavee12a "gxb.local/backend/v2/internal/application/events/wavee12a"
	appeventswavee12b "gxb.local/backend/v2/internal/application/events/wavee12b"
	appeventswavee13a "gxb.local/backend/v2/internal/application/events/wavee13a"
	appeventswavee13b "gxb.local/backend/v2/internal/application/events/wavee13b"
	appeventswavee13c "gxb.local/backend/v2/internal/application/events/wavee13c"
	appeventswavee14a "gxb.local/backend/v2/internal/application/events/wavee14a"
	appeventswavee14b "gxb.local/backend/v2/internal/application/events/wavee14b"
	appeventswavee14c "gxb.local/backend/v2/internal/application/events/wavee14c"
	appeventswavee14d "gxb.local/backend/v2/internal/application/events/wavee14d"
	appeventswavee1a "gxb.local/backend/v2/internal/application/events/wavee1a"
	appeventswavee2 "gxb.local/backend/v2/internal/application/events/wavee2"
	appeventswavee7 "gxb.local/backend/v2/internal/application/events/wavee7"
	appeventswavee8a "gxb.local/backend/v2/internal/application/events/wavee8a"
	appeventswavee8c1 "gxb.local/backend/v2/internal/application/events/wavee8c1"
	appeventswavee8c2 "gxb.local/backend/v2/internal/application/events/wavee8c2"
	appeventswavee8d1 "gxb.local/backend/v2/internal/application/events/wavee8d1"
	appeventswavee8d2 "gxb.local/backend/v2/internal/application/events/wavee8d2"
	appeventswavee8e "gxb.local/backend/v2/internal/application/events/wavee8e"
	appeventswavee8f "gxb.local/backend/v2/internal/application/events/wavee8f"
	appeventswavee8g1 "gxb.local/backend/v2/internal/application/events/wavee8g1"
	appeventswavee8g2 "gxb.local/backend/v2/internal/application/events/wavee8g2"
	appeventswavee8h "gxb.local/backend/v2/internal/application/events/wavee8h"
	appeventswavee8i1a "gxb.local/backend/v2/internal/application/events/wavee8i1a"
	appeventswavee8i1b "gxb.local/backend/v2/internal/application/events/wavee8i1b"
	appeventswavee8i2 "gxb.local/backend/v2/internal/application/events/wavee8i2"
	appeventswavee9a "gxb.local/backend/v2/internal/application/events/wavee9a"
	appeventswavee9b "gxb.local/backend/v2/internal/application/events/wavee9b"
	appeventswavee9c "gxb.local/backend/v2/internal/application/events/wavee9c"
	appeventszhuge "gxb.local/backend/v2/internal/application/events/zhuge"
	"gxb.local/backend/v2/internal/application/frienddm"
	"gxb.local/backend/v2/internal/application/generaldm"
	appgeneration "gxb.local/backend/v2/internal/application/generation"
	"gxb.local/backend/v2/internal/application/gmquestion"
	appgodstrial "gxb.local/backend/v2/internal/application/godstrial"
	appguildcampaign "gxb.local/backend/v2/internal/application/guildcampaign"
	"gxb.local/backend/v2/internal/application/guildcore"
	appguildtea "gxb.local/backend/v2/internal/application/guildtea"
	appevolution "gxb.local/backend/v2/internal/application/heroevolution"
	appherorecommend "gxb.local/backend/v2/internal/application/herorecommend"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	appmailtuning "gxb.local/backend/v2/internal/application/i5/mailtuning"
	appidentity "gxb.local/backend/v2/internal/application/identitylifecycle"
	appillusion "gxb.local/backend/v2/internal/application/illusion"
	appinscription "gxb.local/backend/v2/internal/application/inscription"
	appitemsenergy "gxb.local/backend/v2/internal/application/itemsenergy"
	applibraryforum "gxb.local/backend/v2/internal/application/libraryforum"
	applibrary "gxb.local/backend/v2/internal/application/librarylocal"
	appmarch "gxb.local/backend/v2/internal/application/march"
	appmemoir "gxb.local/backend/v2/internal/application/memoir"
	appmentor "gxb.local/backend/v2/internal/application/mentor"
	"gxb.local/backend/v2/internal/application/missioninputs"
	appoccult "gxb.local/backend/v2/internal/application/occult"
	appotarelease "gxb.local/backend/v2/internal/application/otarelease"
	apppetcampaign "gxb.local/backend/v2/internal/application/petcampaign"
	apppublication "gxb.local/backend/v2/internal/application/publication"
	apppublicprofile "gxb.local/backend/v2/internal/application/publicprofile"
	apprealtime "gxb.local/backend/v2/internal/application/realtimeauth"
	"gxb.local/backend/v2/internal/application/roominvite"
	appsharedroom "gxb.local/backend/v2/internal/application/sharedroom"
	appshop "gxb.local/backend/v2/internal/application/shop"
	appskinshop "gxb.local/backend/v2/internal/application/skinshop"
	"gxb.local/backend/v2/internal/application/socialdismiss"
	"gxb.local/backend/v2/internal/application/socialexchange"
	"gxb.local/backend/v2/internal/application/socialfriendbase"
	"gxb.local/backend/v2/internal/application/socialgift"
	"gxb.local/backend/v2/internal/application/socialinbox"
	"gxb.local/backend/v2/internal/application/socialinvite"
	"gxb.local/backend/v2/internal/application/socialprojection"
	"gxb.local/backend/v2/internal/application/socialrecall"
	"gxb.local/backend/v2/internal/application/socialrelation"
	"gxb.local/backend/v2/internal/application/socialreload"
	appspirit "gxb.local/backend/v2/internal/application/spirit"
	appsummon "gxb.local/backend/v2/internal/application/summon"
	appworldboss "gxb.local/backend/v2/internal/application/worldboss"
	"gxb.local/backend/v2/internal/content/combatcorpus"
	eventscontent "gxb.local/backend/v2/internal/content/events"
	"gxb.local/backend/v2/internal/content/guildcampaigncatalog"
	"gxb.local/backend/v2/internal/content/guildcampaignpolicy"
	"gxb.local/backend/v2/internal/content/guildpolicy"
	"gxb.local/backend/v2/internal/content/guildrentalpolicy"
	"gxb.local/backend/v2/internal/content/guildteapolicy"
	"gxb.local/backend/v2/internal/content/registry"
	dcombat "gxb.local/backend/v2/internal/domain/combat"
	domainevents "gxb.local/backend/v2/internal/domain/events"
	eventflipgift "gxb.local/backend/v2/internal/domain/events/flipgift"
	eventiappacks "gxb.local/backend/v2/internal/domain/events/iappacks"
	eventwavee10a "gxb.local/backend/v2/internal/domain/events/wavee10a"
	eventwavee10b "gxb.local/backend/v2/internal/domain/events/wavee10b"
	eventwavee10c "gxb.local/backend/v2/internal/domain/events/wavee10c"
	eventwavee10d "gxb.local/backend/v2/internal/domain/events/wavee10d"
	eventwavee10e "gxb.local/backend/v2/internal/domain/events/wavee10e"
	eventwavee10f "gxb.local/backend/v2/internal/domain/events/wavee10f"
	eventwavee10g "gxb.local/backend/v2/internal/domain/events/wavee10g"
	eventwavee10h "gxb.local/backend/v2/internal/domain/events/wavee10h"
	eventwavee11b "gxb.local/backend/v2/internal/domain/events/wavee11b"
	eventwavee11c "gxb.local/backend/v2/internal/domain/events/wavee11c"
	eventwavee11d "gxb.local/backend/v2/internal/domain/events/wavee11d"
	eventwavee11e "gxb.local/backend/v2/internal/domain/events/wavee11e"
	eventwavee11f "gxb.local/backend/v2/internal/domain/events/wavee11f"
	eventwavee11g "gxb.local/backend/v2/internal/domain/events/wavee11g"
	eventwavee11h "gxb.local/backend/v2/internal/domain/events/wavee11h"
	eventwavee12a "gxb.local/backend/v2/internal/domain/events/wavee12a"
	eventwavee12b "gxb.local/backend/v2/internal/domain/events/wavee12b"
	eventwavee13a "gxb.local/backend/v2/internal/domain/events/wavee13a"
	eventwavee13b "gxb.local/backend/v2/internal/domain/events/wavee13b"
	eventwavee13c "gxb.local/backend/v2/internal/domain/events/wavee13c"
	eventwavee8a "gxb.local/backend/v2/internal/domain/events/wavee8a"
	eventwavee8c1 "gxb.local/backend/v2/internal/domain/events/wavee8c1"
	eventwavee8c2 "gxb.local/backend/v2/internal/domain/events/wavee8c2"
	eventwavee8e "gxb.local/backend/v2/internal/domain/events/wavee8e"
	eventwavee8f "gxb.local/backend/v2/internal/domain/events/wavee8f"
	eventwavee8g1 "gxb.local/backend/v2/internal/domain/events/wavee8g1"
	eventwavee8h "gxb.local/backend/v2/internal/domain/events/wavee8h"
	eventwavee8i1a "gxb.local/backend/v2/internal/domain/events/wavee8i1a"
	eventwavee8i1b "gxb.local/backend/v2/internal/domain/events/wavee8i1b"
	eventwavee9a "gxb.local/backend/v2/internal/domain/events/wavee9a"
	eventwavee9b "gxb.local/backend/v2/internal/domain/events/wavee9b"
	eventwavee9c "gxb.local/backend/v2/internal/domain/events/wavee9c"
	"gxb.local/backend/v2/internal/domain/identity"
	eventranking "gxb.local/backend/v2/internal/domain/ranking"
	domainspirit "gxb.local/backend/v2/internal/domain/spirit"
	"gxb.local/backend/v2/internal/foundation/clock"
	"gxb.local/backend/v2/internal/foundation/config"
	foundationnewdate "gxb.local/backend/v2/internal/foundation/eventnewdate"
	"gxb.local/backend/v2/internal/foundation/eventrecharge"
	"gxb.local/backend/v2/internal/foundation/eventrechargeboard"
	"gxb.local/backend/v2/internal/foundation/observability"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/policy"
	"gxb.local/backend/v2/internal/foundation/tx"
	heroproj "gxb.local/backend/v2/internal/projection/hero"
	"gxb.local/backend/v2/internal/projection/lobby"
	"gxb.local/backend/v2/internal/protocol/httpedge"
	"gxb.local/backend/v2/internal/protocol/limits"
	"gxb.local/backend/v2/internal/protocol/mids"
	"gxb.local/backend/v2/internal/protocol/replyconformance"
)

// sessionActivityToucher adapts the identity lifecycle service to the stock
// HTTP decorator's activity seam. Each touch is its own operation, so it never
// reuses the request's transaction identity.
type sessionActivityToucher struct {
	service    appidentity.Service
	operations operation.Factory
}

func (t sessionActivityToucher) TouchActivity(ctx context.Context, sessionID identity.SessionID) error {
	current, err := t.operations.New(policy.Set{})
	if err != nil {
		return err
	}
	_, err = t.service.TouchActivity(ctx, sessionID, current)
	return err
}

func main() {
	if len(os.Args) > 1 && os.Args[1] == "catalog" {
		os.Exit(runCatalogCommand(os.Args[2:]))
	}
	cfg := config.FromEnv()
	digestSecret := []byte(os.Getenv("GXB_CREDENTIAL_DIGEST_SECRET"))
	bearerSecret := []byte(os.Getenv("GXB_GAMEPLAY_BEARER_SECRET"))
	redeemSecret := []byte(os.Getenv("GXB_REDEEM_DIGEST_SECRET"))
	keyID := os.Getenv("GXB_DERIVATION_KEY_ID")
	host := os.Getenv("GXB_REALTIME_PUBLIC_HOST")
	port, err := strconv.Atoi(os.Getenv("GXB_REALTIME_PUBLIC_PORT"))
	if err != nil || port <= 0 || port > 65535 || host == "" {
		log.Fatal("GXB_REALTIME_PUBLIC_HOST and valid GXB_REALTIME_PUBLIC_PORT are required")
	}
	if len(cfg.PostgresDSN) == 0 || len(digestSecret) < 16 || len(bearerSecret) < 16 || len(redeemSecret) < 16 || keyID == "" {
		log.Fatal("I5 PostgreSQL/credential/redeem configuration incomplete")
	}
	if cfg.PublicEngineURL == "" {
		log.Fatal("GXB_PUBLIC_ENGINE_URL is required for stock UpdateScene MID20480 discovery")
	}
	retentionPolicies, err := retentionstore.PoliciesFromEnvironment()
	if err != nil {
		log.Fatal(err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	poolConnections := envPositiveInt("GXB_API_DB_POOL_MAX_CONNS", 16)
	pool, err := postgres.Open(ctx, string(cfg.PostgresDSN), postgres.PoolSettings{
		MaxConns: int32(poolConnections), MinConns: 1, MaxConnLifetime: 30 * time.Minute,
		MaxConnIdleTime: 5 * time.Minute, HealthCheckPeriod: 30 * time.Second,
		ApplicationName: "gxb-v2-i6b-api",
	})
	if err != nil {
		log.Fatal(err)
	}
	defer pool.Close()
	if err := pool.Ping(ctx); err != nil {
		log.Fatal(err)
	}
	if err := (restorestore.Store{}).CheckWritable(ctx, pool); err != nil {
		log.Fatalf("refusing to start: %v", err)
	}
	if short, err := postgres.SerializableLockShortfall(ctx, pool); err != nil || len(short) > 0 {
		log.Printf("WARNING: PostgreSQL SSI lock budget below C1 Tier 0, expect 40001 between unrelated players under load: %v %v", short, err)
	}

	var txMetrics observability.Metrics = observability.NopMetrics{}
	txMetricsCfg, txMetricsEnabled, err := observability.JSONLMetricsConfigFromEnv(os.Getenv)
	if err != nil {
		log.Fatalf("invalid transaction metrics configuration: %v", err)
	}
	if txMetricsEnabled {
		sink, err := observability.NewJSONLMetrics(txMetricsCfg)
		if err != nil {
			log.Fatalf("transaction metrics sink: %v", err)
		}
		txMetrics = sink
		defer func() {
			if err := sink.Close(); err != nil {
				log.Printf("transaction metrics close: %v", err)
			}
		}()
	}
	// Admission equals the pool, so an admitted transaction never waits inside pgx where no deadline or order applies (C1-1).
	transactionAdmission := tx.NewSemaphore(poolConnections)
	runner := tx.Runner{DB: pool, Admission: transactionAdmission, Hooks: observability.TxHooks{Metrics: txMetrics}}
	broadcastEmitter := postgres.BroadcastEmitter{Metrics: txMetrics}
	// Deployment must apply migrations first. Gate all HTTP traffic on content readiness.
	contentCtx, contentCancel := context.WithTimeout(ctx, 3*registry.DefaultWriteProfile().OperationTimeout)
	active, contentErr := (registry.Service{Runner: runner, Repo: contentstore.Store{}, Fresh: pool, Providers: registry.DefaultProviderSet()}).ValidateActiveReadiness(contentCtx)
	contentCancel()
	if contentErr != nil {
		log.Fatalf("content startup failed: %v", contentErr)
	}
	log.Printf("content ready revision=%s activation_version=%d", active.Activation.RevisionID, active.Activation.Version)
	activeManifest, err := registry.DecodeManifestStrict(active.ManifestJSON)
	if err != nil {
		log.Fatalf("decode active content manifest for I6B capability qualification: %v", err)
	}
	activityContentCapabilities, err := appactivity.NewStaticContentCapabilities(activeManifest.EnabledCapabilities)
	if err != nil {
		log.Fatalf("I6B content capability set: %v", err)
	}
	activityRegistrations := []appactivity.Registration{{Name: "worldboss", TableID: 1026, RuntimeCapability: "activity.worldboss", Provider: appworldboss.ActivityProvider{Queryer: pool, Directory: i4store.PlayerDirectoryReader{}}}}
	clientActivityIDs, err := eventscontent.ActivityIDs()
	if err != nil {
		log.Fatalf("events activity id catalogue: %v", err)
	}
	displayUnsafeActivities, err := eventscontent.DisplayUnsafeActivityMap()
	if err != nil {
		log.Fatalf("events display-unsafe activity catalogue: %v", err)
	}
	ownedActivityIDs := make(map[int64]struct{}, len(activityRegistrations))
	for _, registration := range activityRegistrations {
		ownedActivityIDs[registration.TableID] = struct{}{}
	}
	eventActivityIDs := make([]int64, 0, len(clientActivityIDs))
	for _, activityID := range clientActivityIDs {
		if _, owned := ownedActivityIDs[activityID]; owned {
			continue
		}
		eventActivityIDs = append(eventActivityIDs, activityID)
	}
	receipts := kernelstore.Store{}
	bearerKeys := appidentity.StaticBearerKeyResolver{Key: appidentity.BearerDerivationKey{ID: keyID, Secret: bearerSecret}}
	dormBundle, e := registry.LoadBuiltinBundle()
	if e != nil {
		log.Fatalf("Dorm source definition: %v", e)
	}
	i5db := i5store.Store{Queryer: pool, StackUsage: appdorm.FurnitureUsage{Owner: dormstore.Store{}, Content: contentstore.Store{Queryer: pool}}}
	contentDB := contentstore.Store{Queryer: pool}
	privileges := commerceprivilege.Provider{Store: commerceprivilegestore.Store{}, Content: contentDB}
	i5svc := appi5.Service{Runner: runner, Store: i5db, Content: contentDB, Privileges: privileges, Functions: appi5.LevelFunctionAnnouncements{}, CampaignClears: campaignstore.TutorialMilestones{}, Directory: i4store.DirectoryLevelProjection{}, Backpack: i5db, Receipts: receipts, ReceiptRead: kernelstore.Reader{Queryer: pool}, RedeemSecret: redeemSecret, Audit: auditstore.Emitter{Pool: pool}, FactObserver: newEventFactObserver()}
	if e := i5svc.ValidateStartup(); e != nil {
		log.Fatalf("I5 startup: %v", e)
	}
	i5svc.CharacterFunctions = characterstore.FunctionPrerequisites{Store: characterstore.Store{Queryer: pool}, Content: contentDB}
	// EA-17: the event module list is built once, after every child's ports
	// exist; the same list feeds MID 229/231, deploy/schedule and settlement.
	eventRechargeMizhu := appeventsrecharge.Child{ActivityID: eventrecharge.MizhuActivityID, Runner: runner, Store: eventstore.Store{}, Events: eventstore.Store{}, Content: contentstore.Store{Queryer: pool}, Charges: commerceprivilegestore.Store{}, Fence: i5db, Players: i4store.PlayerRootLocker{}, Grants: i5svc}
	eventRechargeGoddess := appeventsrecharge.Child{ActivityID: eventrecharge.GoddessActivityID, Runner: runner, Store: eventstore.Store{}, Events: eventstore.Store{}, Content: contentstore.Store{Queryer: pool}, Charges: commerceprivilegestore.Store{}, Fence: i5db, Players: i4store.PlayerRootLocker{}, Grants: i5svc}
	eventSkinconsume := appeventsskinconsume.Child{Runner: runner, Store: eventstore.Store{}, Events: eventstore.Store{}, Content: contentstore.Store{Queryer: pool}, Fence: i5db, Players: i4store.PlayerRootLocker{}, Exchange: i5svc, Privileges: privileges, Balances: i5db, Receipts: receipts, ReceiptRead: kernelstore.Reader{Queryer: pool}, Runs: eventstore.Store{}}
	eventSolarwheel := &appeventssolarwheel.Child{Store: eventstore.Store{}, Content: contentstore.Store{Queryer: pool}, Privileges: privileges, Stacks: i5db}
	eventPetgift := appeventspetgift.Child{Store: eventstore.Store{}, Content: contentstore.Store{Queryer: pool}, Exchange: i5svc, Privileges: privileges, Balances: i5db}
	eventZhuge := appeventszhuge.Service{Timed: appgeneration.TimedRunner{Binder: appgeneration.Binder{Time: postgres.AuthoritativeTime{Queryer: pool}}, Runner: runner}, Fresh: pool,
		Store: eventstore.Store{}, Events: eventstore.Store{}, Content: contentDB, Fence: i5db, Players: i4store.PlayerRootLocker{},
		Costs: appi5.MaterialCostDebiter{Store: i5db, Content: contentDB}, Grants: i5svc, Receipts: receipts, ReceiptRead: kernelstore.Reader{Queryer: pool},
		Roster: characterstore.Store{Queryer: pool}, Stacks: i5db, Privileges: privileges, Levels: i4store.PlayerDirectoryReader{},
		Facts: eventstore.Store{}, Spends: i5store.Store{Queryer: pool}, Gains: i5store.Store{Queryer: pool}}
	i5svc.ServerLevels = i5db
	i5svc.Awakening = &appi5.AwakeningRuntime{Store: i5db, Content: contentDB, Stacks: i5db, Costs: appi5.MaterialCostDebiter{Store: i5db, Content: contentDB}}
	displayService := playerdisplay.Service{Runner: runner, Fresh: pool, Time: postgres.AuthoritativeTime{Queryer: pool}, Players: i4store.PlayerRootLocker{}, Fence: i5db, Store: i5db, Content: contentDB, Receipts: receipts, Privileges: privileges, CosmeticPrivileges: privileges, Inventory: i5db, Population: characterstore.DisplayReader{Store: characterstore.Store{Queryer: pool}, Content: contentDB}, Characters: characterstore.DisplayReader{Store: characterstore.Store{Queryer: pool}, Content: contentDB}, Values: appi5.DisplayValueOwner{Store: i5db, Content: contentDB, Grant: i5svc}, Directory: appdir.Reconciler{Source: i5db, Sink: i4store.DirectoryLevelProjection{}}, SkinItems: contentDB}

	boardRanking := canonicalBoardRanking(pool, runner, contentDB, displayService, receipts)
	// Title origins route by catalog id; the 1 on 1 origin read needs no Combat.
	leagueOrigins := appleague.Service{Store: leaguestore.Store{}, Content: contentDB, Entitlements: i5db}
	displayRoutes := playerdisplay.CatalogOriginRoutes{{Family: "title", First: 100078, Last: 100080, Owner: leagueOrigins}, {Family: "bubble", First: 10002, Last: 10007, Owner: leagueOrigins}, {Family: "title", First: 100104, Last: 100104, Owner: leagueOrigins}, {Family: "title", First: 100111, Last: 100111, Owner: leagueOrigins}, {Family: "title", First: 100114, Last: 100121, Owner: leagueOrigins}, {Family: "title", First: 100059, Last: 100066, Owner: boardRanking}, {Family: "title", First: 100001, Last: 100001, Owner: boardRanking},
		{First: 100002, Last: 100005, Owner: apponeonone.Service{Store: oneononestore.Store{}, Content: contentDB, Entitlements: i5db}},
		{Family: "frame", First: 120001078, Last: 120001078, Owner: apparena.Service{Store: arenastore.Store{}, Content: contentDB}},
		{Family: "avatar", First: 110006001, Last: 110006001, Owner: apparena.Service{Store: arenastore.Store{}, Content: contentDB}}}

	maxHeroColorPolicy := appi5.CurrentMaxHeroColorProvider{}
	heroDB := characterstore.Store{Queryer: pool}
	campaignWorld := appcampaign.Mode{Daily: dailyconsume.Service{Store: dailyconsumestore.Store{}, Costs: appi5.MaterialCostDebiter{Store: i5db, Content: contentDB}}, Store: campaignstore.Store{}, Content: contentDB, Functions: i5db}
	savedPresetSvc := appsavedpreset.MutationService{Runner: runner, Store: heroDB, Fencer: i5db, References: appsavedpreset.ReferenceOwners{Heroes: heroDB, Pets: heroDB}, Receipts: receipts, ReceiptRead: kernelstore.Reader{Queryer: pool}}
	heroEconomy := appi5.HeroProgressionDebiter{Store: i5db, Content: contentDB}
	heroMaterialCosts := appi5.MaterialCostDebiter{Store: i5db, Content: contentDB}
	heroEquipmentResources := appi5.HeroEquipmentResourceDebiter{Store: i5db, Content: contentDB}
	heroEconomyProjection := appi5.ScalarProjector{Runner: runner, Store: i5db, FloorPolicies: contentDB}
	i5CrossOwner := appi5.CrossOwner{Store: i5db, FloorPolicies: contentDB}
	practiceSvc := apppractice.Service{
		Runner: runner, Store: heroDB, Content: contentDB, Privileges: privileges, ReconcileQueryer: pool,
		Deps: apppractice.ServiceDeps{
			Fencer: i5db, HeroOwner: heroDB, PetOwner: heroDB, Level: i5CrossOwner, LevelAndScalar: i5CrossOwner,
			TicketDebit: appi5.LevelAndStackDebiter{Store: i5db, Content: contentDB}, Receipts: receipts, ReceiptRead: kernelstore.Reader{Queryer: pool},
		},
	}
	// The current-client private collection policy admits Normal59 against the
	// pinned origin catalog and canonical unique roster. Legacy paid slots/MID64,
	// Vows305 and the I5 Hero materializer remain separately unqualified.

	heroSvc := apphero.Service{CharacterFunctions: i5svc, AwakeningPositions: &apphero.AwakeningPositionResolver{Raw: characterstore.RawAwakeningStore{}, Content: contentDB, Queryer: pool}, Awakening: struct {
		characterstore.Store
		characterstore.RawAwakeningStore
	}{Store: heroDB}, FreshFacets: characterbirth.FreshHeroFacets(), Journals: librarystore.Store{}, Runner: runner, Timed: appgeneration.TimedRunner{Binder: appgeneration.Binder{Time: postgres.AuthoritativeTime{Queryer: pool}}, Runner: runner}, Store: heroDB, Fencer: i5db, Content: contentDB, Receipts: receipts, ReceiptRead: kernelstore.Reader{Queryer: pool}, ProgressionStore: heroDB, Progression: contentDB, Economy: heroEconomy, Backpack: i5db, AcquisitionStore: heroDB, Acquisition: contentDB, MaterialCosts: heroMaterialCosts, Exchange: i5svc, PlayerLevel: i5CrossOwner, CollectionAdmission: apphero.CatalogCollectionAdmission{Content: contentDB}, Capacity: nil, Equipment: contentDB, EquipmentResources: heroEquipmentResources, Fumo: contentDB, DailyConsume: dailyconsume.Service{Store: dailyconsumestore.Store{}}, Promotion: contentDB, PromotionResources: i5svc, StrictRestoration: i5svc, MaxHeroColorPolicy: maxHeroColorPolicy, RestorationModifier: characterasset.IdentityRestorationModifier{}, RosterProjection: contentDB, AppearanceStore: heroDB, Appearance: contentDB, AppearanceMutationStore: heroDB, AppearanceMutationContent: contentDB, LIVEMutationStore: heroDB, Metrics: txMetrics}
	heroSvc.EquipmentState = &apphero.EquipmentStateReader{Store: heroDB, Content: contentDB, Awakening: heroSvc.AwakeningPositions}
	eventLvbu := appeventslvbu.Service{Timed: appgeneration.TimedRunner{Binder: appgeneration.Binder{Time: postgres.AuthoritativeTime{Queryer: pool}}, Runner: runner}, Fresh: pool, Store: eventstore.Store{}, Events: eventstore.Store{}, Content: contentDB, Fence: i5db, Players: i4store.PlayerRootLocker{}, Costs: heroMaterialCosts, Grants: i5svc, Receipts: receipts, ReceiptRead: kernelstore.Reader{Queryer: pool},
		Heroes: heroSvc, HeroWire: heroproj.StockAwardHero, Fragments: contentDB, Roster: heroDB, Awakenings: characterstore.RawAwakeningStore{}, Privileges: privileges, Stacks: i5db, Balances: i5db}
	eventZhuge.Heroes = heroSvc
	eventZhuge.HeroWire = heroproj.StockAwardHero
	eventZhuge.Fragments = contentDB
	eventZhuge.Directory = i4store.PlayerDirectoryReader{Queryer: pool}
	eventChoiceGrant := appevents.ChoiceGrant{HeroContent: contentDB, Heroes: heroSvc, Fragments: contentDB, Grants: i5svc, HeroWire: heroproj.StockAwardHero}
	eventSevenLoginOwner := eventstore.Store{}
	eventSevenLogin := appeventssevenlogin.Child{
		Store: eventSevenLoginOwner, Events: eventSevenLoginOwner, Claims: eventSevenLoginOwner, Content: contentDB,
		Entitlements: appevents.Entitlements{Claims: eventSevenLoginOwner, Grant: eventChoiceGrant},
	}
	eventHeroForce := &heroforceread.Reader{}
	eventNewOpenService := appeventsnewopenservice.Child{
		Claims: eventstore.Store{}, Gifts: eventstore.ContentGifts{},
		Entitlements: appevents.Entitlements{Claims: eventstore.Store{}, Grant: eventChoiceGrant},
		Facts:        eventstore.Store{}, Spends: i5store.Store{Queryer: pool}, Gains: i5store.Store{Queryer: pool},
		Levels: i4store.PlayerDirectoryReader{}, Campaigns: campaignstore.TutorialMilestones{},
		Heroes: characterstore.Store{Queryer: pool}, Force: eventHeroForce,
		Tower: apppetcampaign.Mode{Store: petcampaignstore.Store{}}, Logins: eventstore.Store{}, Content: contentDB,
	}
	eventNewSevenLogin := appeventsnewsevenlogin.Child{
		Store: eventSevenLoginOwner, Events: eventSevenLoginOwner, Claims: eventSevenLoginOwner, Content: contentDB,
		Entitlements: appevents.Entitlements{Claims: eventSevenLoginOwner, Grant: eventChoiceGrant},
	}
	eventNewDateEntitlements := appevents.Entitlements{Claims: eventstore.Store{}, Grant: eventChoiceGrant}
	eventNewDate1107 := &appeventsnewdate.Child{
		ActivityID: foundationnewdate.FirstActivityID, Store: eventstore.Store{}, Events: eventstore.Store{}, Content: contentDB,
		Entitlements: eventNewDateEntitlements,
		Costs:        appi5.MaterialCostDebiter{Store: i5db, Content: contentDB},
	}
	eventNewDate1126 := &appeventsnewdate.Child{
		ActivityID: foundationnewdate.SecondActivityID, Store: eventstore.Store{}, Events: eventstore.Store{}, Content: contentDB,
		Entitlements: eventNewDateEntitlements,
		Costs:        appi5.MaterialCostDebiter{Store: i5db, Content: contentDB},
	}
	eventSolarwheel.Grant = appevents.ChoiceGrant{HeroContent: contentDB, Heroes: heroSvc, Fragments: contentDB, Grants: i5svc, HeroWire: heroproj.StockAwardHero, Exchange: i5svc}
	// 1058/1072/1073 reuse the claim ledger and the commerceprivilege charge
	// ledger; their only extra port is the generated board catalogue.
	eventRechargeboardEntitlements := appevents.Entitlements{Claims: eventstore.Store{}, Grant: appevents.ChoiceGrant{HeroContent: contentDB, Heroes: heroSvc, Fragments: contentDB, Grants: i5svc, HeroWire: heroproj.StockAwardHero}}
	eventRechargeboardChild := func(activityID int64) appeventsrechargeboard.Child {
		return appeventsrechargeboard.Child{ActivityID: activityID, Entitlements: eventRechargeboardEntitlements, Content: contentDB, Charges: commerceprivilegestore.Store{}, Levels: i4store.PlayerDirectoryReader{}}
	}
	eventRechargeboardPetDay := eventRechargeboardChild(eventrechargeboard.PetDayActivityID)
	eventRechargeboardNewDay := eventRechargeboardChild(eventrechargeboard.NewDayChargeActivityID)
	eventRechargeboardNew := eventRechargeboardChild(eventrechargeboard.NewChargeActivityID)
	// Wave E1 Leaf A (1001/1020/1096/1099) reads the same claim ledger; each gift
	// it grants expands from the content revision the definition deploy pinned.
	eventWaveE1AClaims := eventstore.Store{}
	eventWaveE1AChild := func(activityID int64) appeventswavee1a.Child {
		return appeventswavee1a.Child{
			ActivityID: activityID,
			Entitlements: appevents.Entitlements{
				Claims: eventWaveE1AClaims,
				Grant:  eventChoiceGrant,
			},
			Claims: eventWaveE1AClaims, Charges: commerceprivilegestore.Store{},
			Levels: i4store.PlayerDirectoryReader{}, Gifts: eventstore.ContentGifts{},
		}
	}
	// Wave E2 Leaf A (1022/1208/1023/1131/1209/1224/1074/1035) reads the same
	// claim ledger plus the commerceprivilege charge ledger and the typed-economy
	// spend ledger; every gift it grants expands from the pinned content revision.
	eventWaveE2Spends := i5store.Store{Queryer: pool}
	eventWaveE2Child := func(activityID int64) appeventswavee2.Child {
		return appeventswavee2.Child{
			ActivityID: activityID,
			Entitlements: appevents.Entitlements{
				Claims: eventstore.Store{},
				Grant:  eventChoiceGrant,
			},
			Claims: eventstore.Store{}, Charges: commerceprivilegestore.Store{},
			Spends: eventWaveE2Spends, Gifts: eventstore.ContentGifts{},
		}
	}
	// Wave E8D1 (T0076): 1002 Daily Recharge, 1019 Contract Giveaway, 1047
	// Sakura Recharge Giveaway and 1093 Indonesian Junior Date Battle. Each
	// reads the commerceprivilege charge ledger and reserves one shared claim
	// row per day or per award; the game day of 1002 is the claim period.
	eventWaveE8D1Child := func(activityID int64) appeventswavee8d1.Child {
		return appeventswavee8d1.Child{
			ActivityID: activityID,
			Entitlements: appevents.Entitlements{
				Claims: eventstore.Store{},
				Grant:  eventChoiceGrant,
			},
			Claims: eventstore.Store{}, Charges: commerceprivilegestore.Store{},
			Levels: i4store.PlayerDirectoryReader{}, Gifts: eventstore.ContentGifts{},
		}
	}
	// Wave E8C1 (T0076): 1017 Halloween login gift, 1041 Lantern Festival
	// riddle, 1066 first-anniversary cake and 1095 anniversary share. 1017,
	// 1066 and 1095 reserve one shared claim row per day or award; 1041 only
	// projects its window because its riddle MIDs 242/243/244 are not built.
	eventWaveE8C1Child := func(activityID int64) appeventswavee8c1.Child {
		return appeventswavee8c1.Child{
			ActivityID: activityID,
			Entitlements: appevents.Entitlements{
				Claims: eventstore.Store{},
				Grant:  eventChoiceGrant,
			},
			Claims: eventstore.Store{}, Gifts: eventstore.ContentGifts{},
		}
	}
	// Wave E8C2 (T0076): 1061 Dragon Boat Zongzi and 1081 Single Dog Gift own
	// one MID 231 claim each; 1101 Scholarship Gift and 1192 Wipe-Test Recharge
	// Rebate project display details from the shared claim ledger, the
	// commerceprivilege lifetime charge and the ordinary month-card flag.
	eventWaveE8C2Child := func(activityID int64) appeventswavee8c2.Child {
		return appeventswavee8c2.Child{
			ActivityID: activityID,
			Entitlements: appevents.Entitlements{
				Claims: eventstore.Store{},
				Grant:  eventChoiceGrant,
			},
			Claims: eventstore.Store{}, Charges: commerceprivilegestore.Store{},
			Privileges: privileges, Gifts: eventstore.ContentGifts{},
		}
	}
	// Wave E8G1 (T0076): 1085 New Year Blessing (MID 231 plus 1397/1398), 1147
	// Cao Zhi's Exam Paper (2566/2567) and 1170 Voice Actor Quiz (2657).
	eventWaveE8G1Child := func(activityID int64) *appeventswavee8g1.Child {
		return &appeventswavee8g1.Child{
			ActivityID: activityID,
			Claims:     eventstore.Store{}, Gifts: eventstore.ContentGifts{},
			Profiles: i4store.PlayerDirectoryReader{}, Wishes: eventstore.Store{}, Quiz: eventstore.Store{},
			CvLink: eventstore.Store{}, Events: eventstore.Store{},
			Clock: postgres.AuthoritativeTime{Queryer: pool}, Reads: runner,
			Entitlements: appevents.Entitlements{Claims: eventstore.Store{}, Grant: eventChoiceGrant},
		}
	}
	eventNewYearBlessing := eventWaveE8G1Child(eventwavee8g1.NewYearBlessingActivityID)
	eventTextPaperQuiz := eventWaveE8G1Child(eventwavee8g1.TextPaperQuizActivityID)
	eventCvLink := eventWaveE8G1Child(eventwavee8g1.CvLinkActivityID)
	// Wave E9B (T0076): 1135 Find Gambler Doll, 1139 Multi-Skin Discount,
	// 1212 Mystery Gift, 1230 Charge Skin Rerun and 1087 EN SX Hero Exchange.
	// Every child reserves shared claim rows; 1135/1087 additionally settle a
	// priced purchase through ChoiceGrant and i5.
	eventWaveE9BChild := func(activityID int64) *appeventswavee9b.Child {
		return &appeventswavee9b.Child{
			ActivityID: activityID,
			Claims:     eventstore.Store{}, Gifts: eventstore.ContentGifts{},
			Charges: commerceprivilegestore.Store{}, Heroes: contentDB,
			Roster:     characterstore.Store{Queryer: pool},
			Stacks:     i5store.Store{Queryer: pool},
			Skins:      characterstore.Store{Queryer: pool},
			Appearance: contentDB,
			Rewards:    eventstore.ContentCatalogue{},
			Costs:      appi5.MaterialCostDebiter{Store: i5db, Content: contentDB},
			Entitlements: appevents.Entitlements{
				Claims: eventstore.Store{},
				Grant:  eventChoiceGrant,
			},
		}
	}
	eventWaveE9BZhangheDoll := eventWaveE9BChild(eventwavee9b.ZhangheDollActivityID)
	eventWaveE9BMultiskin := eventWaveE9BChild(eventwavee9b.MultiskinActivityID)
	eventWaveE9BMysteryGift := eventWaveE9BChild(eventwavee9b.MysteryGiftActivityID)
	eventWaveE9BChargeSkin := eventWaveE9BChild(eventwavee9b.ChargeSkinActivityID)
	eventWaveE9BHeroExchange := eventWaveE9BChild(eventwavee9b.HeroExchangeActivityID)
	// Wave E10B (T0076): 1050 Sakura Outing, 1069 Junior Date, 1182 New Server
	// Seven-Day Login, 1201 New First Charge and 1214 Five Blessings. Every
	// child reserves shared claim rows; 1050/1069/1214 read the shared login,
	// charge, spend, gain and fact ledgers. 1110 and 1215 are DISPLAY.
	eventWaveE10BChild := func(activityID int64) *appeventswavee10b.Child {
		return &appeventswavee10b.Child{
			ActivityID: activityID,
			Claims:     eventstore.Store{}, Gifts: eventstore.ContentGifts{},
			Charges: commerceprivilegestore.Store{}, Logins: eventstore.Store{},
			Stacks: i5store.Store{Queryer: pool}, Facts: eventstore.Store{},
			Spends: i5store.Store{Queryer: pool}, Gains: i5store.Store{Queryer: pool},
			Rewards: eventstore.ContentCatalogue{},
			Entitlements: appevents.Entitlements{
				Claims: eventstore.Store{},
				Grant:  eventChoiceGrant,
			},
		}
	}
	eventWaveE10BSakuraOuting := eventWaveE10BChild(eventwavee10b.SakuraOutingActivityID)
	eventWaveE10BJuniorDate := eventWaveE10BChild(eventwavee10b.JuniorDateActivityID)
	eventWaveE10BNewServerLogin := eventWaveE10BChild(eventwavee10b.NewServerLoginActivityID)
	eventWaveE10BNewFirstCharge := eventWaveE10BChild(eventwavee10b.NewFirstChargeActivityID)
	eventWaveE10BWufu := eventWaveE10BChild(eventwavee10b.WufuActivityID)
	// Wave E10F (T0076): 1196 Combat Power Ranking reads the stored top-five
	// force board through the events rank bridge and mails its reward ranges at
	// occurrence end; 1155 New Server Push Pack serves details and buys through
	// the commerce tap with occurrence-scoped claim rows.
	eventWaveE10FRankings := eventstore.RankingBridge{Store: rankingstore.Store{}}
	eventWaveE10FCombatPower := &appeventswavee10f.Child{
		ActivityID: eventwavee10f.CombatPowerRankingActivityID, BoardPolicy: eventranking.TopForceBoard.Policy,
		Rankings: eventWaveE10FRankings, Profiles: i4store.PlayerDirectoryReader{},
		Rewards: eventstore.ContentCatalogue{}, Mail: appi5.SettlementMail{Store: i5store.Store{Queryer: pool}},
	}
	eventWaveE10FNewServerPush := &appeventswavee10f.Child{
		ActivityID: eventwavee10f.NewServerPushActivityID,
		Claims:     eventstore.Store{}, Gifts: eventstore.ContentGifts{}, Rewards: eventstore.ContentCatalogue{},
		Definitions: eventstore.Store{}, Occurrences: eventstore.Store{},
	}
	// Wave E9C (T0076): 1076 Element Fusion Exchange (MID 1330) and 1168
	// Consume Pool (MID 2656). Both keep their state in player_event_claims:
	// fusion recipes and reward levels from the fx:/aw: rows, pool draws,
	// points and exchange limits from the draw:/day:/ex: rows.
	eventWaveE9CGrant := appevents.ChoiceGrant{HeroContent: contentDB, Heroes: heroSvc, Fragments: contentDB, Grants: i5svc,
		HeroWire: heroproj.StockAwardHero, Exchange: i5svc}
	eventWaveE9CChild := func(activityID int64) *appeventswavee9c.Child {
		return &appeventswavee9c.Child{
			ActivityID: activityID,
			Claims:     eventstore.Store{}, Gifts: eventstore.ContentGifts{},
			Costs:        appi5.MaterialCostDebiter{Store: i5db, Content: contentDB},
			Entitlements: appevents.Entitlements{Claims: eventstore.Store{}, Grant: eventWaveE9CGrant},
		}
	}
	eventWaveE9CFusion := eventWaveE9CChild(eventwavee9c.ElementFusionActivityID)
	eventWaveE9CPool := eventWaveE9CChild(eventwavee9c.ConsumePoolActivityID)
	// Wave E10E (T0076): 1183 Love Letter Delivery (MIDs 2725/2726/2727) and
	// 1144 Sakura Festival 3 (MID 2562 compose, MID 231 shop exchange). Every
	// counter is an aggregate over the shared claim ledger.
	eventWaveE10EChild := func(activityID int64) *appeventswavee10e.Child {
		return &appeventswavee10e.Child{
			ActivityID: activityID, ClaimCounts: eventstore.Store{}, ClaimResets: eventstore.Store{},
			Privileges: privileges, Rewards: eventstore.ContentCatalogue{},
			Costs: appi5.MaterialCostDebiter{Store: i5db, Content: contentDB},
			Entitlements: appevents.Entitlements{
				Claims: eventstore.Store{},
				Grant:  eventChoiceGrant,
			},
		}
	}
	eventWaveE10ELoveLetter := eventWaveE10EChild(eventwavee10e.LoveLetterActivityID)
	eventWaveE10ESakuraFestival := eventWaveE10EChild(eventwavee10e.SakuraFestivalActivityID)
	// Wave E8D2 (T0076): 1063 Pet Growth Gift Pack, 1098 Barley Bank and 1205
	// Mi Zhu's Treasure Vault claim from the shared charge and claim ledgers;
	// 1213 Xiao Qiao Supply Box is an item-only IAP pack resolved on the tap.
	eventWaveE8D2Child := func(activityID int64) appeventswavee8d2.Child {
		return appeventswavee8d2.Child{
			ActivityID: activityID,
			Entitlements: appevents.Entitlements{
				Claims: eventstore.Store{},
				Grant:  eventChoiceGrant,
			},
			Claims: eventstore.Store{}, Charges: commerceprivilegestore.Store{},
			Levels: i4store.PlayerDirectoryReader{}, Gifts: eventstore.ContentGifts{},
			Occurrences: eventstore.Store{}, Purchases: commerceprivilegestore.Store{},
		}
	}
	eventWaveE8D2SupplyBox := eventWaveE8D2Child(1213)
	// 1004 and 1029 keep their own progress rows and grant the compiled
	// activity_fund.lua / activity_online.lua gift ids through the pinned
	// content revision; the shared claim ledger still records every 1004 tier.
	eventGrowthFund := &appeventsgrowthfund.Child{
		Store: eventstore.Store{}, Claims: eventstore.Store{}, Levels: i4store.PlayerDirectoryReader{},
		Privileges: privileges, Gifts: eventstore.ContentGifts{}, Debiter: appi5.MaterialCostDebiter{Store: i5db, Content: contentDB},
		Entitlements: appevents.Entitlements{Claims: eventstore.Store{}, Grant: eventChoiceGrant},
	}
	eventOnlineGift := &appeventsonlinegift.Child{
		Store: eventstore.Store{}, Levels: i4store.PlayerDirectoryReader{},
		Gifts: eventstore.ContentGifts{}, Grant: eventChoiceGrant,
	}
	// 1228 claims once per seven-day bucket while the player owns the month
	// gift bag item; the weekly gifts expand from the pinned content revision.
	eventMonthGift := &appeventsmonthgift.Child{
		Claims: eventstore.Store{}, Stacks: i5db, Gifts: eventstore.ContentGifts{},
		Entitlements: appevents.Entitlements{Claims: eventstore.Store{}, Grant: eventChoiceGrant},
	}
	// Wave E4 (I11A_EVENTS_WAVE_E4_V1): 1044 VIP weekly packs, 1097 Growing
	// Mushroom (MID 1888 + MID 231), 1173 month-card gift, and the IAP
	// purchase-pack activities (1115/1176/1191/1150/1172/1204/1233) plus the
	// 1163 Google-ad gift bags (Wave E9A).
	eventVIPWeekly := appeventsvipweekly.Child{
		Claims: eventstore.Store{}, Gifts: eventstore.ContentGifts{}, Privileges: privileges, Balances: i5db,
		Grant: appevents.ChoiceGrant{HeroContent: contentDB, Heroes: heroSvc, Fragments: contentDB, Grants: i5svc, HeroWire: heroproj.StockAwardHero, Exchange: i5svc},
	}
	eventSmallMonthCard := &appeventssmallmonthcard.Child{
		Claims: eventstore.Store{}, Entitlements: appevents.Entitlements{Claims: eventstore.Store{}, Grant: eventChoiceGrant},
	}
	eventMonthCard := appeventsmonthcard.Child{
		Claims: eventstore.Store{}, Gifts: eventstore.ContentGifts{}, Privileges: privileges,
		Entitlements: appevents.Entitlements{Claims: eventstore.Store{}, Grant: eventChoiceGrant},
	}
	eventIAPPackResolver := appeventsiappacks.Resolver{
		Occurrences: eventstore.Store{}, Charges: commerceprivilegestore.Store{}, Claims: eventstore.Store{},
		Gifts: eventstore.ContentGifts{}, Definitions: eventstore.Store{}, Grant: eventChoiceGrant,
	}
	eventIAPPackChild := func(activityID int64) appeventsiappacks.Child {
		return appeventsiappacks.Child{ActivityID: activityID, Resolver: eventIAPPackResolver}
	}
	// Wave E5 (I11A_EVENTS_WAVE_E5_V1): 1018 Point Exchange, 1229 Contract
	// Exchange (MID 3033), 1180 Secret Shop (MIDs 2752/2753/2759), and 1185
	// Academy Supermarket (MIDs 2762..2766).
	eventExchangeGrant := appevents.ChoiceGrant{HeroContent: contentDB, Heroes: heroSvc, Fragments: contentDB, Grants: i5svc, HeroWire: heroproj.StockAwardHero, Exchange: i5svc}
	eventPointExchange := appeventspointexchange.Child{
		Claims: eventstore.Store{}, Gifts: eventstore.ContentGifts{}, Facts: eventstore.Store{},
		Gains: i5store.Store{Queryer: pool}, Grant: eventChoiceGrant,
	}
	eventStoneExchange := &appeventsstoneexchange.Child{
		Claims: eventstore.Store{}, Heroes: contentDB, Grant: eventExchangeGrant,
	}
	eventSecretShop := &appeventssecretshop.Child{
		Store: eventstore.Store{}, Claims: eventstore.Store{}, Gifts: eventstore.ContentGifts{},
		Costs: appi5.MaterialCostDebiter{Store: i5db, Content: contentDB}, Grant: eventExchangeGrant,
		Entitlements: appevents.Entitlements{Claims: eventstore.Store{}, Grant: eventChoiceGrant},
	}
	eventAcademyMarket := &appeventsacademymarket.Child{
		Store: eventstore.Store{}, Grant: eventExchangeGrant, Runs: eventstore.Store{},
	}
	// Wave E6 (I11A_EVENTS_WAVE_E6_V1): 1090 Lucky Wheel-Moon (MID 1554),
	// 1121 Consume Gift (MID 2464), and 1122 Charge Gift (MID 2465).
	eventMoonWheel := &appeventsmoonwheel.Child{
		Store: eventstore.Store{}, Content: contentDB, Privileges: privileges,
		Stacks: i5db, Charges: commerceprivilegestore.Store{}, Grant: eventExchangeGrant,
	}
	eventConsumeGift := &appeventsflipgift.Child{
		ActivityID: eventflipgift.ConsumeGiftActivityID, Store: eventstore.Store{}, Grant: eventExchangeGrant,
	}
	eventChargeGift := &appeventsflipgift.Child{
		ActivityID: eventflipgift.ChargeGiftActivityID, Store: eventstore.Store{},
		Charges: commerceprivilegestore.Store{}, Grant: eventExchangeGrant,
	}
	// Wave E7B (I11A_EVENTS_WAVE_E7B_V1): 1187 Anniversary Gacha 2 (MID 231
	// pull + MID 3107 guarantee) and 1161 Lucky Card Match (MIDs 2581/2580 +
	// the MID 231 score shop).
	eventAnniversaryGacha := &appeventsanniversarygacha.Child{
		Store: eventstore.Store{}, Logins: eventstore.Store{}, Facts: eventstore.Store{},
		ChargeCoins: commerceprivilegestore.Store{}, Grant: eventExchangeGrant,
	}
	eventCardMatch := &appeventscardmatch.Child{
		Store: eventstore.Store{}, Costs: heroMaterialCosts, Grant: eventExchangeGrant,
	}
	// Wave E7 (T0074A): 1054 kite login, 1136 level charge gift, 1156 five-star
	// cultivation plan and 1166 growth fund. The three charge families resolve
	// their own event charge ids before the Wave E4 pack resolver sees them.
	eventKiteLogin := &appeventskitelogin.Child{
		Store: eventSevenLoginOwner, Claims: eventSevenLoginOwner,
		Gifts: eventstore.ContentGifts{}, Entitlements: appevents.Entitlements{Claims: eventSevenLoginOwner, Grant: eventChoiceGrant},
	}
	// Wave E8A: three commerce-independent LOGIN_DAY windows (1034 spring,
	// 1043 children's day, 1048 sakura) share the seven-login state table.
	eventWaveE8ASpring := &appeventswavee8a.Child{
		ActivityID: eventwavee8a.SpringLoginActivityID, Store: eventSevenLoginOwner, Claims: eventSevenLoginOwner,
		Gifts: eventstore.ContentGifts{}, Entitlements: appevents.Entitlements{Claims: eventSevenLoginOwner, Grant: eventChoiceGrant},
	}
	eventWaveE8APeace := &appeventswavee8a.Child{
		ActivityID: eventwavee8a.PeaceLoginActivityID, Store: eventSevenLoginOwner, Claims: eventSevenLoginOwner,
		Gifts: eventstore.ContentGifts{}, Entitlements: appevents.Entitlements{Claims: eventSevenLoginOwner, Grant: eventChoiceGrant},
	}
	eventWaveE8ASakura := &appeventswavee8a.Child{
		ActivityID: eventwavee8a.SakuraLoginActivityID, Store: eventSevenLoginOwner, Claims: eventSevenLoginOwner,
		Gifts: eventstore.ContentGifts{}, Entitlements: appevents.Entitlements{Claims: eventSevenLoginOwner, Grant: eventChoiceGrant},
	}
	// Wave E8F: the skin warm-up pair (1189 pre-order, 1190 official sale)
	// keeps no state of its own; its heat and charge counters are the
	// commerceprivilege charge ledger and its one claim row is player_event_claims.
	eventWaveE8FChild := func(activityID int64) appeventswavee8f.Child {
		return appeventswavee8f.Child{
			ActivityID: activityID, Occurrences: eventstore.Store{}, Charges: commerceprivilegestore.Store{},
			Gifts: eventstore.ContentGifts{}, Entitlements: appevents.Entitlements{Claims: eventstore.Store{}, Grant: eventChoiceGrant},
		}
	}
	// Wave E8E: 1140 and 1197 Training Battle, 1146 Skin Warm-Up Event 2 and
	// 1164 Anniversary Voice-Actor Warm-Up. The two training windows read the
	// fixed partner hero row; 1146 and 1164 have no single partner. Every award
	// is a shared player_event_claims row and 1164's claim only records
	// participation.
	eventWaveE8EChild := func(activityID int64) appeventswavee8e.Child {
		return appeventswavee8e.Child{
			ActivityID: activityID, Claims: eventstore.Store{},
			Heroes: characterstore.Store{Queryer: pool}, Facts: eventstore.Store{}, Gifts: eventstore.ContentGifts{},
			Entitlements: appevents.Entitlements{Claims: eventstore.Store{}, Grant: eventChoiceGrant},
		}
	}
	// Wave E8G2 (T0076): 1179 New Year Twenty-Four Trials reads nine cumulative
	// producers from the fact, spend and gain read ports, keeps every mission
	// claim in the shared entitlement ledger and grants the selected final skin.
	eventWaveE8G2 := appeventswavee8g2.Child{
		ActivityID: 1179, Claims: eventstore.Store{}, Gifts: eventstore.ContentGifts{},
		Facts: eventstore.Store{}, Spends: i5store.Store{Queryer: pool}, Gains: i5store.Store{Queryer: pool},
		Content: contentDB, Rewards: eventstore.ContentCatalogue{},
		Entitlements: appevents.Entitlements{Claims: eventstore.Store{}, Grant: eventChoiceGrant},
	}
	// Wave E8I1A (T0076): 1024 Server Recharge, 1040 Rare Hero Giveaway, 1108
	// Skin Charge, 1130 Skin Discount, 1133 Moegirls Battle Gift and 1143
	// Goddess Blessing. Every counter is the commerceprivilege charge ledger,
	// the shared claim ledger, the i5 spend ledger or the privilege root; 1133
	// buys its gift through i5's union settler. No window keeps state.
	eventWaveE8I1AGrant := appevents.ChoiceGrant{HeroContent: contentDB, Heroes: heroSvc, Fragments: contentDB, Grants: i5svc,
		HeroWire: heroproj.StockAwardHero, Exchange: i5svc}
	eventWaveE8I1AChild := func(activityID int64) appeventswavee8i1a.Child {
		return appeventswavee8i1a.Child{
			ActivityID:   activityID,
			Entitlements: appevents.Entitlements{Claims: eventstore.Store{}, Grant: eventWaveE8I1AGrant},
			Claims:       eventstore.Store{}, Charges: commerceprivilegestore.Store{},
			ServerPlayers: commerceprivilegestore.Store{}, Privileges: privileges,
			Spends: i5store.Store{Queryer: pool}, Occurrences: eventstore.Store{},
			Gifts: eventstore.ContentGifts{},
		}
	}
	// 1143's rebate settles inside the charge tap: the child resolves the
	// running occurrence and grants only the cumulative difference.
	eventWaveE8I1ARebate := eventWaveE8I1AChild(eventwavee8i1a.GoddessBlessingActivityID)
	// Wave E8H (T0076): 1178 Returning Player Event reads the socialrecall
	// completed-task projection and records the returning player's confirmed
	// summoner through the socialrecall owner (MID 2730).
	eventWaveE8H := &appeventswavee8h.Child{
		ActivityID: eventwavee8h.ActivityID, Claims: eventstore.Store{}, Gifts: eventstore.ContentGifts{},
		Recalls: socialrecallstore.ReturningReader{},
		Bindings: socialrecall.ReturningBinder{
			Players: i4store.PlayerRootLocker{}, Directory: i4store.PlayerDirectoryReader{}, Owner: socialrecallstore.Store{},
			Rules: contentDB, Presence: presencestore.Store{},
		},
		Names:        i4store.PlayerDirectoryReader{},
		Entitlements: appevents.Entitlements{Claims: eventstore.Store{}, Grant: eventChoiceGrant},
	}
	// Wave E10C (T0076-E10C): 1106 and 1206 are the two Zhanghe chest
	// windows (dedicated MIDs 3104/3108) and 1137 Alice Candy Box (MID 2548).
	// The chests settle a priced hero draw through ChoiceGrant and i5; 1137
	// keeps its daily recharge-point redemptions in the shared claim ledger.
	eventWaveE10CChild := func(activityID int64) *appeventswavee10c.Child {
		return &appeventswavee10c.Child{
			ActivityID: activityID, Claims: eventstore.Store{}, Gifts: eventstore.ContentGifts{},
			Charges: commerceprivilegestore.Store{}, Privileges: privileges,
			Costs:        appi5.MaterialCostDebiter{Store: i5db, Content: contentDB},
			Entitlements: appevents.Entitlements{Claims: eventstore.Store{}, Grant: eventExchangeGrant},
		}
	}
	eventWaveE10C1106 := eventWaveE10CChild(eventwavee10c.Activity1106ID)
	eventWaveE10C1206 := eventWaveE10CChild(eventwavee10c.Activity1206ID)
	eventWaveE10C1137 := eventWaveE10CChild(eventwavee10c.Activity1137ID)
	// Wave E10G (T0076-E10G): 1064 Anniversary Jigsaw (MIDs 1168/1169) and
	// 1186 Jigsaw 2 (1173/1174). Both windows read the five shared producers
	// (gain, fact, spend and content scroll mapping) and keep placements and
	// reward rows in the shared claim ledger.
	eventWaveE10GChild := func(activityID int64) *appeventswavee10g.Child {
		return &appeventswavee10g.Child{
			ActivityID: activityID, Claims: eventstore.Store{}, Gifts: eventstore.ContentGifts{},
			Facts: eventstore.Store{}, Gains: i5store.Store{Queryer: pool},
			Spends: i5store.Store{Queryer: pool}, Content: contentDB,
			Entitlements: appevents.Entitlements{Claims: eventstore.Store{}, Grant: eventChoiceGrant},
		}
	}
	eventWaveE10G1064 := eventWaveE10GChild(eventwavee10g.Activity1064ID)
	eventWaveE10G1186 := eventWaveE10GChild(eventwavee10g.Activity1186ID)
	// Wave E10H (T0076-E10H): 1075 Firework Display (dedicated MIDs 1328 send
	// and 1329 photo) and 1089 Lantern Festival Yuanxiao Cooking (dedicated
	// MIDs 1552 start and 1553 finish). Both keep their progress and their small
	// mutable state in the shared claim ledger; 1075 redeems its shop and 1089
	// feeds its cooked yuanxiao through MID 231.
	eventWaveE10HChild := func(activityID int64) *appeventswavee10h.Child {
		return &appeventswavee10h.Child{
			ActivityID: activityID, Claims: eventstore.Store{}, Gifts: eventstore.ContentGifts{},
			Names:        i4store.PlayerDirectoryReader{},
			Costs:        appi5.MaterialCostDebiter{Store: i5db, Content: contentDB},
			Entitlements: appevents.Entitlements{Claims: eventstore.Store{}, Grant: eventExchangeGrant},
		}
	}
	eventWaveE10H1075 := eventWaveE10HChild(eventwavee10h.ActivityFireworkID)
	eventWaveE10H1089 := eventWaveE10HChild(eventwavee10h.ActivityYuanxiaoID)
	// Wave E11F (T0076): 1222 Gift Pack Push (MIDs 2993/2994/2995/2996) and
	// 1184 Tutoring (MIDs 2755/2757/2758). Pushes, clicks, condition increments,
	// attempts and daily resets are shared claim rows; no state table is added.
	eventWaveE11FChild := func(activityID int64) *appeventswavee11f.Child {
		return &appeventswavee11f.Child{
			ActivityID: activityID, Claims: eventstore.Store{},
			Costs:        appi5.MaterialCostDebiter{Store: i5db, Content: contentDB},
			Charges:      commerceprivilegestore.Store{},
			Scalars:      i5db,
			Occurrences:  eventstore.Store{},
			Clock:        postgres.AuthoritativeTime{Queryer: pool},
			Reads:        runner,
			Entitlements: appevents.Entitlements{Claims: eventstore.Store{}},
		}
	}
	eventWaveE11F1222 := eventWaveE11FChild(eventwavee11f.ActivityGiftPushID)
	eventWaveE11F1184 := eventWaveE11FChild(eventwavee11f.ActivityTutorID)
	// Wave E11G (T0076-E11G): 1036 New Year Red Envelope (MIDs 235-238 and
	// 1795) and 1051 Sakura Lucky Packet (MIDs 249-252). Packets, grabs and
	// logs are claim rows; the sendable stock is an occurrence-scoped fact.
	eventWaveE11GChild := func(activityID int64) *appeventswavee11g.Child {
		return &appeventswavee11g.Child{
			ActivityID: activityID, Claims: eventstore.Store{}, Facts: eventstore.Store{},
			Directory: i4store.PlayerDirectoryReader{}, Occurrences: eventstore.Store{},
			Charges: commerceprivilegestore.Store{},
			Clock:   postgres.AuthoritativeTime{Queryer: pool}, Reads: runner,
			Entitlements: appevents.Entitlements{Claims: eventstore.Store{}, Grant: eventChoiceGrant},
		}
	}
	eventWaveE11G1036 := eventWaveE11GChild(eventwavee11g.ActivityRedEnvelopeID)
	eventWaveE11G1051 := eventWaveE11GChild(eventwavee11g.ActivitySakuraPacketID)
	i5svc.ActivityPackets = appeventswavee11g.DailyEmitter{Red: eventWaveE11G1036, Sakura: eventWaveE11G1051}
	// Wave E11E (T0076-E11E): 1070 Star Treasure Hunt (MIDs 1296-1300 plus its
	// MID 231 dig) and 1138 Stick Bless (MIDs 2542/2545/2546/2547/2553 plus its
	// MID 231 exchange). The board, floors, points and rank rows all live in the
	// shared claim ledger, so the wave adds no migration; the record and rank
	// arrows are read-only projections of the same rows.
	eventWaveE11EStar := &appeventswavee11e.StarTreasure{
		ActivityID: eventwavee11e.ActivityStarTreasureID, Claims: eventstore.Store{},
		Records: eventstore.Store{}, Rewards: eventstore.ContentCatalogue{},
		Profiles: i4store.PlayerDirectoryReader{}, Events: eventstore.Store{},
		Clock: postgres.AuthoritativeTime{Queryer: pool}, Reads: runner,
		Costs:        appi5.MaterialCostDebiter{Store: i5db, Content: contentDB},
		Entitlements: appevents.Entitlements{Claims: eventstore.Store{}, Grant: eventExchangeGrant},
	}
	eventWaveE11EStick := &appeventswavee11e.StickBless{
		ActivityID: eventwavee11e.ActivityStickBlessID, Claims: eventstore.Store{},
		Ranks: eventstore.Store{}, Rewards: eventstore.ContentCatalogue{},
		Profiles: i4store.PlayerDirectoryReader{}, Events: eventstore.Store{},
		Clock: postgres.AuthoritativeTime{Queryer: pool}, Reads: runner,
		Costs:        appi5.MaterialCostDebiter{Store: i5db, Content: contentDB},
		Mail:         appi5.SettlementMail{Store: i5store.Store{Queryer: pool}},
		Entitlements: appevents.Entitlements{Claims: eventstore.Store{}, Grant: eventExchangeGrant},
	}
	// Wave E9A (T0076-E9A): 1028 New Year Gift Packs, 1031 Skin Sale,
	// 1039 Spring Festival Packs and 1046 Sakura Sale sell the compiled
	// activity tables for crystal through the shared entitlement ledger.
	eventWaveE9AChild := func(activityID int64) appeventswavee9a.Child {
		return appeventswavee9a.Child{
			ActivityID: activityID, Claims: eventstore.Store{}, Gifts: eventstore.ContentGifts{},
			Privileges: privileges, Levels: i4store.PlayerDirectoryReader{},
			Entitlements: appevents.Entitlements{Claims: eventstore.Store{}, Grant: eventExchangeGrant},
		}
	}
	eventWaveE9ANewYear := eventWaveE9AChild(eventwavee9a.NewYearActivityID)
	eventWaveE9ASkin := eventWaveE9AChild(eventwavee9a.SkinActivityID)
	eventWaveE9ASpringFestival := eventWaveE9AChild(eventwavee9a.SpringFestivalActivityID)
	eventWaveE9ASakuraSell := eventWaveE9AChild(eventwavee9a.SakuraSellActivityID)
	// Wave E8I1B (T0076): 1174 Katy's Tour Souvenirs and 1181 Lily's Pledge and
	// Oath sell one paid souvenir calendar each, 1234 Chenshou's Travel Training
	// sells a chapter board with an all-player bonus, 1159 binds one VIP recall
	// level and sells its paid pack, and 1195 grants the VIP welfare gift. Every
	// details projection reads the shared claim ledger, the per-product purchase
	// counter, the campaign clear facts and the privilege snapshot.
	eventWaveE8I1BChild := func(activityID int64) *appeventswavee8i1b.Child {
		return &appeventswavee8i1b.Child{
			ActivityID: activityID, Claims: eventstore.Store{}, Gifts: eventstore.ContentGifts{},
			Purchases: commerceprivilegestore.Store{}, Campaigns: campaignstore.TutorialMilestones{},
			Privileges: privileges, Profiles: i4store.PlayerDirectoryReader{}, Occurrences: eventstore.Store{},
			Scalars:      i5db,
			Entitlements: appevents.Entitlements{Claims: eventstore.Store{}, Grant: eventChoiceGrant},
		}
	}
	eventKatySouvenir := eventWaveE8I1BChild(eventwavee8i1b.KatySouvenirActivityID)
	eventLilySouvenir := eventWaveE8I1BChild(eventwavee8i1b.LilySouvenirActivityID)
	eventChenshouTravel := eventWaveE8I1BChild(eventwavee8i1b.ChenshouTravelActivityID)
	eventVipRecall := eventWaveE8I1BChild(eventwavee8i1b.VipRecallActivityID)
	eventVipFreeGift := eventWaveE8I1BChild(eventwavee8i1b.VipFreeGiftActivityID)
	// Wave E10A (T0076): 1037 Spring Dial, 1068 Gashapon, 1086 VIP Box Draw,
	// 1160 Pet Grow Up, 1175 Magic Vending Machine and 1227 Alice Box 2. The
	// five claiming activities keep every progress row in the shared claim
	// ledger; 1175 only projects the summon owner's Magic target.
	eventWaveE10AChild := func(activityID int64) *appeventswavee10a.Child {
		return &appeventswavee10a.Child{
			ActivityID: activityID, Claims: eventstore.Store{}, ClaimCounts: eventstore.Store{},
			Gifts: eventstore.ContentGifts{}, Logins: eventstore.Store{}, Facts: eventstore.Store{},
			ChargeCoins: commerceprivilegestore.Store{}, Spends: i5store.Store{Queryer: pool},
			Privileges: privileges, MagicTarget: summonstore.Store{},
			Costs:        appi5.MaterialCostDebiter{Store: i5db, Content: contentDB},
			Entitlements: appevents.Entitlements{Claims: eventstore.Store{}, Grant: eventChoiceGrant},
		}
	}
	eventWaveE10A1037 := eventWaveE10AChild(eventwavee10a.SpringDialActivityID)
	eventWaveE10A1068 := eventWaveE10AChild(eventwavee10a.GashaponActivityID)
	eventWaveE10A1086 := eventWaveE10AChild(eventwavee10a.VIPBoxDrawActivityID)
	eventWaveE10A1160 := eventWaveE10AChild(eventwavee10a.PetGrowUpActivityID)
	eventWaveE10A1175 := eventWaveE10AChild(eventwavee10a.MagicVendingActivityID)
	eventWaveE10A1227 := eventWaveE10AChild(eventwavee10a.AliceBox2ActivityID)
	// Wave E8I2 (T0076): 1124 and 1231 Hot Spring gift sheets claim from the
	// window charge through dedicated MID 3105/3109; 1128 New Growth Fund buys
	// with crystal through MID 2052 and claims its level rebates through MID
	// 231. Every effect lands in the shared claim ledger, so the wave adds no
	// migration.
	eventHotSpring1124 := &appeventswavee8i2.HotSpring{
		ActivityID: 1124, Claims: eventstore.Store{}, Charges: commerceprivilegestore.Store{},
		Gifts:        eventstore.ContentGifts{},
		Entitlements: appevents.Entitlements{Claims: eventstore.Store{}, Grant: eventChoiceGrant},
	}
	eventHotSpring1231 := &appeventswavee8i2.HotSpring{
		ActivityID: 1231, Claims: eventstore.Store{}, Charges: commerceprivilegestore.Store{},
		Gifts:        eventstore.ContentGifts{},
		Entitlements: appevents.Entitlements{Claims: eventstore.Store{}, Grant: eventChoiceGrant},
	}
	eventFundNew1128 := &appeventswavee8i2.Fund{
		Claims: eventstore.Store{}, Levels: i4store.PlayerDirectoryReader{}, Privileges: privileges,
		Costs:        appi5.MaterialCostDebiter{Store: i5db, Content: contentDB},
		Entitlements: appevents.Entitlements{Claims: eventstore.Store{}, Grant: eventChoiceGrant},
	}
	// Wave E10D (T0076): 1207 Lukang's paper-card house (MIDs 2976/2977),
	// 1220 Girls' Treasure (MID 2992) and 1223 the Contract bug-ticket shop
	// (MID 3004). Progress, pity and the purchase count are shared claim rows.
	eventWaveE10DChild := func(activityID int64) *appeventswavee10d.Child {
		return &appeventswavee10d.Child{
			ActivityID: activityID, Claims: eventstore.Store{}, Gifts: eventstore.ContentGifts{},
			Costs:        appi5.MaterialCostDebiter{Store: i5db, Content: contentDB},
			Entitlements: appevents.Entitlements{Claims: eventstore.Store{}, Grant: eventExchangeGrant},
		}
	}
	eventWaveE10D1207 := eventWaveE10DChild(eventwavee10d.Activity1207ID)
	eventWaveE10D1220 := eventWaveE10DChild(eventwavee10d.Activity1220ID)
	eventWaveE10D1223 := eventWaveE10DChild(eventwavee10d.Activity1223ID)
	// Wave E11B (T0076): 1142 Valentine's gift (MIDs 2549/2550) and 1153 New
	// White Day gift (MIDs 2551/2552). Gives and receives are claim rows and
	// the two boards are bounded aggregates over them.
	eventWaveE11BChild := func(activityID int64) *appeventswavee11b.Child {
		return &appeventswavee11b.Child{
			ActivityID: activityID, Claims: eventstore.Store{},
			Costs:       appi5.MaterialCostDebiter{Store: i5db, Content: contentDB},
			Catalogue:   eventstore.ContentCatalogue{},
			Directory:   i4store.PlayerDirectoryReader{},
			Ledger:      eventstore.Store{},
			Mail:        appi5.SettlementMail{Store: i5store.Store{Queryer: pool}},
			Occurrences: eventstore.Store{},
			Clock:       postgres.AuthoritativeTime{Queryer: pool},
			Reads:       runner,
		}
	}
	eventWaveE11B1142 := eventWaveE11BChild(eventwavee11b.Activity1142ID)
	eventWaveE11B1153 := eventWaveE11BChild(eventwavee11b.Activity1153ID)
	// Wave E11C (T0076): 1125 Snow Fight (MIDs 2466/2467 and the MID 231 hit),
	// 1129 Da Call (MID 2544 and the MID 231 personal rows) and 1152 Party Star
	// Award (MID 2572 and the MID 231 missions). Every count is a claim-ledger
	// aggregate, so the wave adds no migration.
	eventWaveE11CChild := func(activityID int64) *appeventswavee11c.Child {
		return &appeventswavee11c.Child{
			ActivityID: activityID,
			Claims:     eventstore.Store{}, Support: eventstore.Store{}, Scores: eventstore.Store{},
			Profiles: i4store.PlayerDirectoryReader{}, Gifts: eventstore.ContentGifts{},
			Charges: commerceprivilegestore.Store{}, Facts: eventstore.Store{}, Rankings: eventstore.RankingBridge{Store: rankingstore.Store{}},
			BoardPolicy:  eventranking.TopForceBoard.Policy,
			Costs:        appi5.MaterialCostDebiter{Store: i5db, Content: contentDB},
			Entitlements: appevents.Entitlements{Claims: eventstore.Store{}, Grant: eventExchangeGrant},
			Occurrences:  eventstore.Store{}, Reader: runner,
		}
	}
	eventWaveE11C1125 := eventWaveE11CChild(eventwavee11c.Activity1125ID)
	eventWaveE11C1129 := eventWaveE11CChild(eventwavee11c.Activity1129ID)
	eventWaveE11C1152 := eventWaveE11CChild(eventwavee11c.Activity1152ID)
	// Wave E11D (T0076-E11D): 1171 Decode (MIDs 2688/2689/2690) and 1055 Lucky
	// Scratch Card (MIDs 1040/1041/1042/1043). Each board is one mutable state
	// row in the shared claim ledger; every reward is a shared claim row.
	eventWaveE11DChild := func(activityID int64) *appeventswavee11d.Child {
		return &appeventswavee11d.Child{
			ActivityID: activityID, Claims: eventstore.Store{}, Gifts: eventstore.ContentGifts{},
			Stacks: i5store.Store{Queryer: pool}, Facts: eventstore.Store{},
			Spends: i5store.Store{Queryer: pool}, Gains: i5store.Store{Queryer: pool}, Content: contentDB,
			Levels:       i4store.PlayerDirectoryReader{},
			Costs:        appi5.MaterialCostDebiter{Store: i5db, Content: contentDB},
			Entitlements: appevents.Entitlements{Claims: eventstore.Store{}, Grant: eventExchangeGrant},
		}
	}
	eventWaveE11D1171 := eventWaveE11DChild(eventwavee11d.Activity1171ID)
	eventWaveE11D1055 := eventWaveE11DChild(eventwavee11d.Activity1055ID)
	// Wave E11H (T0076): 1151 Sakura Wishes (MIDs 3035/2569) and 1198 Sakura
	// Wishes 2 (MIDs 3003/2848). The two chests draw from their compiled
	// activity_chest_us tables; the pity counter and the super-chest claims are
	// shared claim rows, so the wave adds no migration.
	eventWaveE11HChild := func(activityID int64) *appeventswavee11h.Child {
		return &appeventswavee11h.Child{
			ActivityID: activityID, Claims: eventstore.Store{}, Privileges: privileges,
			Costs:        appi5.MaterialCostDebiter{Store: i5db, Content: contentDB},
			Entitlements: appevents.Entitlements{Claims: eventstore.Store{}, Grant: eventExchangeGrant},
		}
	}
	eventWaveE11H1151 := eventWaveE11HChild(eventwavee11h.Activity1151ID)
	eventWaveE11H1198 := eventWaveE11HChild(eventwavee11h.Activity1198ID)
	// Wave E12A (T0076): 1117 the Two Years senior's gift (MID 2407) and its
	// per-friend received read (MID 2408). The give counter and one receive row
	// per gift unit are shared claim rows, so the wave adds no migration.
	eventWaveE12A := &appeventswavee12a.Child{
		ActivityID: eventwavee12a.Activity1117ID, Claims: eventstore.Store{},
		Costs:       appi5.MaterialCostDebiter{Store: i5db, Content: contentDB},
		Catalogue:   eventstore.ContentCatalogue{},
		Directory:   i4store.PlayerDirectoryReader{},
		Mail:        appi5.SettlementMail{Store: i5store.Store{Queryer: pool}},
		Occurrences: eventstore.Store{},
		Clock:       postgres.AuthoritativeTime{Queryer: pool},
		Reads:       runner,
	}
	// Wave E12B (T0076-E12B): 1225 Happy Balloon Game (MIDs 3024..3028). The
	// round, pool, 16-slot board and mission chain are one mutable claim row;
	// every reward is a shared i5 grant, so the wave adds no migration.
	eventWaveE12B := &appeventswavee12b.Child{
		ActivityID: eventwavee12b.ActivityID, Claims: eventstore.Store{},
		Costs:        appi5.MaterialCostDebiter{Store: i5db, Content: contentDB},
		Entitlements: appevents.Entitlements{Claims: eventstore.Store{}, Grant: eventExchangeGrant},
	}
	// Wave E14A (T0076): 1199 Eternal Night (Polar Night), MIDs 2880-2894 and
	// 2896. The map chain, gacha pity and boss attempts are JSON claim rows and
	// the damage board reuses the shared period aggregate, so the wave adds no
	// migration; 1199 is per-server (activity.lua all_server=0).
	eventWaveE14A := &appeventswavee14a.Child{
		Claims: eventstore.Store{}, Board: eventstore.Store{}, Occurrences: eventstore.Store{},
		Profiles: i4store.PlayerDirectoryReader{},
		Costs:    appi5.MaterialCostDebiter{Store: i5db, Content: contentDB}, Energy: i5svc,
		Catalogue:    eventstore.ContentCatalogue{},
		Entitlements: appevents.Entitlements{Claims: eventstore.Store{}, Grant: eventExchangeGrant},
		Clock:        postgres.AuthoritativeTime{Queryer: pool}, Reads: runner,
	}
	// Wave E13A (T0076): 1038 Nian Boss and 1065 Thief Boss (MIDs 629-635).
	// The per-player state, the server damage board and the fire count are
	// append-only rows of the shared claim ledger, so the wave adds no
	// migration; 1038 is per-server (activity.lua all_server=0) and 1065 too.
	eventWaveE13A := &appeventswavee13a.Child{
		Claims: eventstore.Store{}, Board: eventstore.Store{}, Occurrences: eventstore.Store{},
		Profiles: i4store.PlayerDirectoryReader{}, Guilds: guildstore.Store{},
		Costs:      appi5.MaterialCostDebiter{Store: i5db, Content: contentDB},
		Privileges: privileges, Catalogue: eventstore.ContentCatalogue{},
		Entitlements: appevents.Entitlements{Claims: eventstore.Store{}, Grant: eventChoiceGrant},
		Clock:        postgres.AuthoritativeTime{Queryer: pool}, Reads: runner,
	}
	// Wave E13B (T0076): 1226 Summer Festival fishing (MIDs 3009/3016-3023).
	// The equipped gear, exp, buy counters and award flag are one shared claim
	// row and each fish's best catch is one more, so the wave adds no migration.
	eventWaveE13BFishing := &appeventswavee13b.Fishing{
		ActivityID: eventwavee13b.ActivityFishingID, Claims: eventstore.Store{},
		Records: eventstore.Store{}, ServerCollect: eventstore.Store{},
		Gifts: eventstore.ContentGifts{}, Stacks: i5store.Store{Queryer: pool},
		Profiles: i4store.PlayerDirectoryReader{}, Catalogue: eventstore.ContentCatalogue{}, Events: eventstore.Store{},
		Clock: postgres.AuthoritativeTime{Queryer: pool}, Reads: runner,
		Costs:        appi5.MaterialCostDebiter{Store: i5db, Content: contentDB},
		Entitlements: appevents.Entitlements{Claims: eventstore.Store{}, Grant: eventExchangeGrant},
	}
	// Wave E13C (T0076): 1116 Happy Lottery (MIDs 2208-2211) and 1148 Consume
	// Lottery (MIDs 2224-2228). Picks, per-player state and the settled-round
	// markers are shared claim rows, so the wave adds no migration.
	eventWaveE13CChild := func(activityID int64) *appeventswavee13c.Child {
		return &appeventswavee13c.Child{
			ActivityID: activityID, Claims: eventstore.Store{},
			Stacks: i5store.Store{Queryer: pool}, Charges: commerceprivilegestore.Store{},
			Directory: i4store.PlayerDirectoryReader{}, Occurrences: eventstore.Store{},
			Clock: postgres.AuthoritativeTime{Queryer: pool}, Catalogue: eventstore.ContentCatalogue{},
			Costs:        appi5.MaterialCostDebiter{Store: i5db, Content: contentDB},
			Mail:         appi5.SettlementMail{Store: i5store.Store{Queryer: pool}},
			Entitlements: appevents.Entitlements{Claims: eventstore.Store{}, Grant: eventExchangeGrant},
			Reads:        runner,
		}
	}
	eventWaveE13C1116 := eventWaveE13CChild(eventwavee13c.ActivityHappyID)
	eventWaveE13C1148 := eventWaveE13CChild(eventwavee13c.ActivityConsumeID)
	// Wave E14B (T0076-E14B): 1132 Snow Brawl (MIDs 2529..2541). The player
	// state, the arena point board, the fight records and the replayable battle
	// reports are claim-ledger rows, so the wave adds no migration.
	eventWaveE14B := &appeventswavee14b.Child{
		Claims: eventstore.Store{}, Board: eventstore.Store{}, Occurrences: eventstore.Store{},
		Profiles: i4store.PlayerDirectoryReader{}, Costs: appi5.MaterialCostDebiter{Store: i5db, Content: contentDB},
		Entitlements: appevents.Entitlements{Claims: eventstore.Store{}, Grant: eventChoiceGrant},
		Clock:        postgres.AuthoritativeTime{Queryer: pool}, Reads: runner, Fresh: pool,
		Timed:   appgeneration.TimedRunner{Binder: appgeneration.Binder{Time: postgres.AuthoritativeTime{Queryer: pool}}, Runner: runner},
		Content: contentDB, Fence: i5db, Players: i4store.PlayerRootLocker{},
	}
	// Wave E14D (T0076): 1232 the 5th Anniversary Party (MIDs 3040-3054,
	// 3072-3078). Journey, capsule, boss and party state are claim rows; rank
	// and server health awards mail at settlement, so the wave adds no migration.
	eventWaveE14D := &appeventswavee14d.Child{
		Claims: eventstore.Store{}, Board: eventstore.Store{}, Occurrences: eventstore.Store{},
		Directory: i4store.PlayerDirectoryReader{}, Inventory: i5db,
		Costs:     appi5.MaterialCostDebiter{Store: i5db, Content: contentDB},
		Catalogue: eventstore.ContentCatalogue{},
		Mail:      appi5.SettlementMail{Store: i5store.Store{Queryer: pool}},
	}
	// Wave E14C (T0076): 1203 Ragnarok (MIDs 2928-2959). The player state, the
	// co-op rooms and the two rank boards are rows of the shared claim ledger,
	// so the wave adds no migration.
	eventWaveE14C := &appeventswavee14c.Child{
		Claims: eventstore.Store{}, Board: eventstore.Store{}, Occurrences: eventstore.Store{},
		Profiles: i4store.PlayerDirectoryReader{}, Stacks: i5store.Store{Queryer: pool},
		Costs: appi5.MaterialCostDebiter{Store: i5db, Content: contentDB}, Catalogue: eventstore.ContentCatalogue{},
		Facts: eventstore.Store{}, Spends: i5store.Store{Queryer: pool}, Gains: i5store.Store{Queryer: pool}, Content: contentDB,
		RoomNotices:  postgres.RagnarokRoomWakeupEmitter{Pool: pool},
		Entitlements: appevents.Entitlements{Claims: eventstore.Store{}, Grant: eventChoiceGrant},
		Clock:        postgres.AuthoritativeTime{Queryer: pool}, Reads: runner,
	}
	eventLevelCharge := &appeventswavee7.LevelCharge{
		Occurrences: eventstore.Store{}, Purchases: commerceprivilegestore.Store{},
		Levels: i4store.PlayerDirectoryReader{}, Gifts: eventstore.ContentGifts{}, Grant: eventExchangeGrant,
	}
	eventCultivate := &appeventswavee7.Cultivate{
		Occurrences: eventstore.Store{}, Purchases: commerceprivilegestore.Store{}, Claims: eventstore.Store{},
		Spends: i5store.Store{Queryer: pool}, Heroes: characterstore.Store{Queryer: pool},
		Lifetime: commerceprivilegestore.Store{}, Stones: contentDB, Gifts: eventstore.ContentGifts{}, Grant: eventExchangeGrant,
		Entitlements: appevents.Entitlements{Claims: eventstore.Store{}, Grant: eventChoiceGrant},
	}
	eventFundNew := &appeventswavee7.FundNew{
		Occurrences: eventstore.Store{}, Purchases: commerceprivilegestore.Store{}, Claims: eventstore.Store{},
		Levels: i4store.PlayerDirectoryReader{}, Entitlements: appevents.Entitlements{Claims: eventstore.Store{}, Grant: eventChoiceGrant},
	}
	eventWaveE7Router := appeventswavee7.Router{
		Resolvers: []appeventswavee7.PackResolver{eventLevelCharge, eventCultivate, eventFundNew}, Fallback: eventIAPPackResolver,
	}
	// 1213's two charge ids per supply box resolve before the Wave E7 router.
	eventWaveE8D2Router := appeventswavee8d2.Router{
		Resolvers: []appeventswavee8d2.PackResolver{eventWaveE8D2SupplyBox}, Fallback: eventWaveE7Router,
	}
	// Wave E8I1B resolves its fifteen recall pack ids and three souvenir/travel
	// pack ids before the Wave E8D2/E7 routers and the generic IAP resolver.
	eventWaveE8I1BResolver := appeventswavee8i1b.Resolver{
		Occurrences: eventstore.Store{}, Claims: eventstore.Store{},
		Purchases: commerceprivilegestore.Store{}, Gifts: eventstore.ContentGifts{},
	}
	eventWaveE8I1BRouter := appeventswavee8d2.Router{
		Resolvers: []appeventswavee8d2.PackResolver{eventWaveE8I1BResolver}, Fallback: eventWaveE8D2Router,
	}
	// Wave E10F resolves 1155's six new-server push charge ids before the other
	// event pack routers and the generic IAP resolver.
	eventWaveE10FPacks := appeventswavee10f.PackResolver{
		Occurrences: eventstore.Store{}, Claims: eventstore.Store{},
		Gifts: eventstore.ContentGifts{}, Definitions: eventstore.Store{},
	}
	eventWaveE10FRouter := appeventswavee8d2.Router{
		Resolvers: []appeventswavee8d2.PackResolver{eventWaveE10FPacks}, Fallback: eventWaveE8I1BRouter,
	}
	// EA-17: the module list and its dependent activity registry are built
	// after the completed lvbu/zhuge service values exist, so one validated
	// registration source feeds MID 229/231, deploy/schedule and settlement.
	eventModules, err := appevents.NewModules(append(appevents.CoreModules(), appeventslvbu.Module(eventstore.Store{}, contentstore.Store{Queryer: pool}, appi5.SettlementMail{Store: i5store.Store{Queryer: pool}}, &eventLvbu), appeventsrecharge.Module(eventRechargeMizhu), appeventsrecharge.Module(eventRechargeGoddess), appeventsrechargeboard.Module(eventRechargeboardPetDay), appeventsrechargeboard.Module(eventRechargeboardNewDay), appeventsrechargeboard.Module(eventRechargeboardNew), appeventswavee1a.Module(eventWaveE1AChild(appeventswavee1a.FirstRechargeActivityID)), appeventswavee1a.Module(eventWaveE1AChild(appeventswavee1a.SevenDayGoalActivityID)), appeventswavee1a.Module(eventWaveE1AChild(appeventswavee1a.MondayPackActivityID)), appeventswavee1a.Module(eventWaveE1AChild(appeventswavee1a.BeginnerAssistActivityID)), appeventswavee2.Module(eventWaveE2Child(appeventswavee2.Recharge1022ActivityID)), appeventswavee2.Module(eventWaveE2Child(appeventswavee2.Recharge1208ActivityID)), appeventswavee2.Module(eventWaveE2Child(appeventswavee2.Spend1023ActivityID)), appeventswavee2.Module(eventWaveE2Child(appeventswavee2.Spend1131ActivityID)), appeventswavee2.Module(eventWaveE2Child(appeventswavee2.Spend1209ActivityID)), appeventswavee2.Module(eventWaveE2Child(appeventswavee2.SpendItem1224ActivityID)), appeventswavee2.Module(eventWaveE2Child(appeventswavee2.Spend1074ActivityID)), appeventswavee2.Module(eventWaveE2Child(appeventswavee2.CumulativeActivityID)), appeventswavee8d1.Module(eventWaveE8D1Child(1002)), appeventswavee8d1.Module(eventWaveE8D1Child(1019)), appeventswavee8d1.Module(eventWaveE8D1Child(1047)), appeventswavee8d1.Module(eventWaveE8D1Child(1093)), appeventswavee8d2.Module(eventWaveE8D2Child(1063)), appeventswavee8d2.Module(eventWaveE8D2Child(1098)), appeventswavee8d2.Module(eventWaveE8D2Child(1205)), appeventswavee8d2.Module(eventWaveE8D2SupplyBox), appeventswavee8c1.Module(eventWaveE8C1Child(eventwavee8c1.HalloweenActivityID)), appeventswavee8c1.Module(eventWaveE8C1Child(eventwavee8c1.LanternActivityID)), appeventswavee8c1.Module(eventWaveE8C1Child(eventwavee8c1.AnniversaryCakeActivityID)), appeventswavee8c1.Module(eventWaveE8C1Child(eventwavee8c1.AnniversaryShareActivityID)), appeventswavee8c2.Module(eventWaveE8C2Child(eventwavee8c2.ZongziActivityID)), appeventswavee8c2.Module(eventWaveE8C2Child(eventwavee8c2.SingleDogActivityID)), appeventswavee8c2.Module(eventWaveE8C2Child(eventwavee8c2.ScholarshipActivityID)), appeventswavee8c2.Module(eventWaveE8C2Child(eventwavee8c2.WipeRebateActivityID)), appeventswavee8e.Module(eventWaveE8EChild(eventwavee8e.TrainingActivityID)), appeventswavee8e.Module(eventWaveE8EChild(eventwavee8e.SkinWarmup2ActivityID)), appeventswavee8e.Module(eventWaveE8EChild(eventwavee8e.CvWarmupActivityID)), appeventswavee8e.Module(eventWaveE8EChild(eventwavee8e.Training2ActivityID)), appeventswavee8g1.Module(eventNewYearBlessing), appeventswavee8g1.Module(eventTextPaperQuiz), appeventswavee8g1.Module(eventCvLink), appeventswavee9a.Module(eventWaveE9ANewYear), appeventswavee9a.Module(eventWaveE9ASkin), appeventswavee9a.Module(eventWaveE9ASpringFestival), appeventswavee9a.Module(eventWaveE9ASakuraSell), appeventswavee9b.Module(eventWaveE9BZhangheDoll), appeventswavee9b.Module(eventWaveE9BMultiskin), appeventswavee9b.Module(eventWaveE9BMysteryGift), appeventswavee9b.Module(eventWaveE9BChargeSkin), appeventswavee9b.Module(eventWaveE9BHeroExchange), appeventswavee9c.Module(eventWaveE9CFusion), appeventswavee9c.Module(eventWaveE9CPool), appeventswavee10b.Module(eventWaveE10BSakuraOuting), appeventswavee10b.Module(eventWaveE10BJuniorDate), appeventswavee10b.Module(eventWaveE10BNewServerLogin), appeventswavee10b.Module(eventWaveE10BNewFirstCharge), appeventswavee10b.Module(eventWaveE10BWufu), appeventswavee10a.Module(eventWaveE10A1037), appeventswavee10a.Module(eventWaveE10A1068), appeventswavee10a.Module(eventWaveE10A1086), appeventswavee10a.Module(eventWaveE10A1160), appeventswavee10a.Module(eventWaveE10A1175), appeventswavee10a.Module(eventWaveE10A1227), appeventswavee10c.Module(eventWaveE10C1106), appeventswavee10c.Module(eventWaveE10C1206), appeventswavee10c.Module(eventWaveE10C1137), appeventswavee10d.Module(eventWaveE10D1207), appeventswavee10d.Module(eventWaveE10D1220), appeventswavee10d.Module(eventWaveE10D1223), appeventswavee10e.Module(eventWaveE10ELoveLetter), appeventswavee10e.Module(eventWaveE10ESakuraFestival), appeventswavee10f.Module(eventWaveE10FCombatPower), appeventswavee10f.Module(eventWaveE10FNewServerPush), appeventswavee10g.Module(eventWaveE10G1064), appeventswavee10g.Module(eventWaveE10G1186), appeventswavee10h.Module(eventWaveE10H1075), appeventswavee10h.Module(eventWaveE10H1089), appeventssevenlogin.Module(eventSevenLogin), appeventsnewsevenlogin.Module(eventNewSevenLogin), appeventsnewdate.Module(eventNewDate1107), appeventsnewdate.Module(eventNewDate1126), appeventsnewopenservice.Module(eventNewOpenService), appeventsskinconsume.Module(eventSkinconsume), appeventspetgift.Module(eventPetgift), appeventssolarwheel.Module(eventSolarwheel), appeventsgrowthfund.Module(eventGrowthFund), appeventsonlinegift.Module(eventOnlineGift), appeventsmonthgift.Module(eventMonthGift), appeventsvipweekly.Module(eventVIPWeekly), appeventssmallmonthcard.Module(eventSmallMonthCard), appeventsmonthcard.Module(eventMonthCard), appeventsiappacks.Module(eventIAPPackChild(eventiappacks.TimeLimit1115ActivityID)), appeventsiappacks.Module(eventIAPPackChild(eventiappacks.TimeLimit1176ActivityID)), appeventsiappacks.Module(eventIAPPackChild(eventiappacks.TimeLimit1191ActivityID)), appeventsiappacks.Module(eventIAPPackChild(eventiappacks.MonthLimit1150ActivityID)), appeventsiappacks.Module(eventIAPPackChild(eventiappacks.MonthLimit1172ActivityID)), appeventsiappacks.Module(eventIAPPackChild(eventiappacks.MonthLimit1204ActivityID)), appeventsiappacks.Module(eventIAPPackChild(eventiappacks.Select1233ActivityID)), appeventsiappacks.Module(eventIAPPackChild(eventiappacks.GoogleAd1163ActivityID)), appeventspointexchange.Module(eventPointExchange), appeventsstoneexchange.Module(eventStoneExchange), appeventssecretshop.Module(eventSecretShop), appeventsacademymarket.Module(eventAcademyMarket), appeventsmoonwheel.Module(eventMoonWheel), appeventsflipgift.Module(eventConsumeGift), appeventsflipgift.Module(eventChargeGift), appeventsanniversarygacha.Module(eventAnniversaryGacha), appeventscardmatch.Module(eventCardMatch), appeventskitelogin.Module(eventKiteLogin), appeventswavee8a.Module(eventWaveE8ASpring), appeventswavee8a.Module(eventWaveE8APeace), appeventswavee8a.Module(eventWaveE8ASakura), appeventswavee8f.Module(eventWaveE8FChild(eventwavee8f.PreorderActivityID)), appeventswavee8f.Module(eventWaveE8FChild(eventwavee8f.SaleActivityID)), appeventswavee8g2.Module(eventWaveE8G2), appeventswavee8h.Module(eventWaveE8H), appeventswavee8i1a.Module(eventWaveE8I1AChild(1024)), appeventswavee8i1a.Module(eventWaveE8I1AChild(1040)), appeventswavee8i1a.Module(eventWaveE8I1AChild(1108)), appeventswavee8i1a.Module(eventWaveE8I1AChild(1130)), appeventswavee8i1a.Module(eventWaveE8I1AChild(1133)), appeventswavee8i1a.Module(eventWaveE8I1AChild(1143)), appeventswavee8i2.HotSpringModule(eventHotSpring1124), appeventswavee8i2.HotSpringModule(eventHotSpring1231), appeventswavee8i2.FundModule(eventFundNew1128), appeventswavee8i1b.Module(eventKatySouvenir), appeventswavee8i1b.Module(eventLilySouvenir), appeventswavee8i1b.Module(eventChenshouTravel), appeventswavee8i1b.Module(eventVipRecall), appeventswavee8i1b.Module(eventVipFreeGift), appeventswavee7.LevelChargeModule(eventLevelCharge), appeventswavee7.CultivateModule(eventCultivate), appeventswavee7.FundNewModule(eventFundNew), appeventswavee11b.Module(eventWaveE11B1142), appeventswavee11b.Module(eventWaveE11B1153), appeventswavee11c.Module(eventWaveE11C1125), appeventswavee11c.Module(eventWaveE11C1129), appeventswavee11c.Module(eventWaveE11C1152), appeventswavee11f.Module(eventWaveE11F1222), appeventswavee11f.Module(eventWaveE11F1184), appeventswavee11d.Module(eventWaveE11D1171), appeventswavee11d.Module(eventWaveE11D1055), appeventswavee11g.Module(eventWaveE11G1036), appeventswavee11g.Module(eventWaveE11G1051), appeventswavee11e.StarModule(eventWaveE11EStar), appeventswavee11e.StickModule(eventWaveE11EStick), appeventswavee11h.Module(eventWaveE11H1151), appeventswavee11h.Module(eventWaveE11H1198), appeventswavee12a.Module(eventWaveE12A), appeventswavee12b.Module(eventWaveE12B), appeventswavee13a.Module(eventwavee13a.ActivityNianBossID, eventWaveE13A), appeventswavee13a.Module(eventwavee13a.ActivityThiefBossID, eventWaveE13A), appeventswavee13b.Module(eventWaveE13BFishing), appeventswavee13c.HappyModule(eventWaveE13C1116), appeventswavee13c.ConsumeModule(eventWaveE13C1148), appeventswavee14a.Module(eventWaveE14A), appeventswavee14b.Module(eventWaveE14B), appeventswavee14d.Module(eventWaveE14D), appeventswavee14c.Module(eventWaveE14C), appeventszhuge.Module(eventstore.Store{}, contentDB, eventZhuge, appeventszhuge.NotebookReads{Facts: eventstore.Store{}, Spends: i5store.Store{Queryer: pool}, Gains: i5store.Store{Queryer: pool}}))...)
	if err != nil {
		log.Fatalf("events modules: %v", err)
	}
	eventMutations := appevents.MutationRunner{
		Timed:  appgeneration.TimedRunner{Binder: appgeneration.Binder{Time: postgres.AuthoritativeTime{Queryer: pool}}, Runner: runner},
		Events: eventstore.Store{}, Fence: i5db, Players: i4store.PlayerRootLocker{},
		Receipts: receipts, ReceiptRead: kernelstore.Reader{Queryer: pool}, Modules: eventModules,
	}
	eventSolarwheel.Mutations = &eventMutations
	eventAnniversaryGacha.Mutations = &eventMutations
	eventCardMatch.Mutations = &eventMutations
	eventNewYearBlessing.Mutations = &eventMutations
	eventTextPaperQuiz.Mutations = &eventMutations
	eventCvLink.Mutations = &eventMutations
	eventWaveE10A1037.Mutations = &eventMutations
	eventWaveE10A1068.Mutations = &eventMutations
	eventWaveE10A1086.Mutations = &eventMutations
	eventWaveE10A1160.Mutations = &eventMutations
	eventWaveE10A1227.Mutations = &eventMutations
	eventWaveE10D1207.Mutations = &eventMutations
	eventWaveE10D1220.Mutations = &eventMutations
	eventWaveE10D1223.Mutations = &eventMutations
	eventWaveE11C1125.Mutations = &eventMutations
	eventWaveE11C1129.Mutations = &eventMutations
	eventWaveE11C1152.Mutations = &eventMutations
	eventGrowthFund.Mutations = &eventMutations
	eventMonthGift.Mutations = &eventMutations
	eventSmallMonthCard.Mutations = &eventMutations
	eventNewDate1107.Mutations = &eventMutations
	eventNewDate1126.Mutations = &eventMutations
	eventStoneExchange.Mutations = &eventMutations
	eventSecretShop.Mutations = &eventMutations
	eventAcademyMarket.Mutations = &eventMutations
	eventMoonWheel.Mutations = &eventMutations
	eventConsumeGift.Mutations = &eventMutations
	eventChargeGift.Mutations = &eventMutations
	eventWaveE8H.Mutations = &eventMutations
	eventHotSpring1124.Mutations = &eventMutations
	eventHotSpring1231.Mutations = &eventMutations
	eventFundNew1128.Mutations = &eventMutations
	eventWaveE9CFusion.Mutations = &eventMutations
	eventWaveE9CPool.Mutations = &eventMutations
	eventWaveE10C1106.Mutations = &eventMutations
	eventWaveE10C1206.Mutations = &eventMutations
	eventWaveE10C1137.Mutations = &eventMutations
	eventWaveE10ELoveLetter.Mutations = &eventMutations
	eventWaveE10ESakuraFestival.Mutations = &eventMutations
	eventWaveE10G1064.Mutations = &eventMutations
	eventWaveE10G1186.Mutations = &eventMutations
	eventWaveE10H1075.Mutations = &eventMutations
	eventWaveE10H1089.Mutations = &eventMutations
	eventWaveE11B1142.Mutations = &eventMutations
	eventWaveE11B1153.Mutations = &eventMutations
	eventWaveE11F1222.Mutations = &eventMutations
	eventWaveE11F1184.Mutations = &eventMutations
	eventWaveE11D1171.Mutations = &eventMutations
	eventWaveE11D1055.Mutations = &eventMutations
	eventWaveE11G1036.Mutations = &eventMutations
	eventWaveE11G1051.Mutations = &eventMutations
	eventWaveE11EStar.Mutations = &eventMutations
	eventWaveE11EStick.Mutations = &eventMutations
	eventWaveE11H1151.Mutations = &eventMutations
	eventWaveE11H1198.Mutations = &eventMutations
	eventWaveE12A.Mutations = &eventMutations
	eventWaveE13A.Mutations = &eventMutations
	eventWaveE13BFishing.Mutations = &eventMutations
	eventWaveE13C1116.Mutations = &eventMutations
	eventWaveE13C1148.Mutations = &eventMutations
	eventWaveE14A.Mutations = &eventMutations
	eventWaveE14B.Mutations = &eventMutations
	eventWaveE14D.Mutations = &eventMutations
	eventWaveE14C.Mutations = &eventMutations
	if err := eventModules.RegisterBattleModes(); err != nil {
		log.Fatalf("events battle modes: %v", err)
	}
	activityRegistrations = append(activityRegistrations, appevents.ActivityRegistrations(eventstore.Store{}, pool, appevents.DisplayUnsafeActivities(displayUnsafeActivities), eventModules, eventActivityIDs)...)
	activityProviders, err := appactivity.NewRegistry(activityRegistrations, activityContentCapabilities)
	if err != nil {
		log.Fatalf("I6B Activity provider registry: %v", err)
	}
	activityDirectory := appactivity.Directory{Registry: activityProviders}
	activityRuntime := appactivity.Runtime{Directory: activityDirectory, Time: postgres.AuthoritativeTime{Queryer: pool}}
	petAcquisitionDebit := appi5.PetAcquisitionDebiter{Store: i5db, Content: contentDB}
	petExpDebit := appi5.PetExpDebiter{Store: i5db, Content: contentDB}
	petTimed := appgeneration.TimedRunner{Binder: appgeneration.Binder{Time: postgres.AuthoritativeTime{Queryer: pool}}, Runner: runner}
	librarySvc := applibrary.Service{Timed: heroSvc.Timed, Reads: runner, Heroes: characterstore.LibraryHeroPort{Store: heroDB}, Library: librarystore.Store{}, Content: contentDB, Players: i4store.PlayerRootLocker{}, Fence: i5db, Costs: heroMaterialCosts, Receipts: receipts, Metrics: txMetrics, Broadcast: broadcastEmitter}
	librarySvc.Achievements = appachievement.Service{Store: achievementstore.Store{Metrics: txMetrics}, Content: contentDB, Population: librarySvc}
	librarySvc.Stacks = i5db
	librarySvc.Skins = heroDB
	forumSvc := applibraryforum.Service{Timed: heroSvc.Timed, Reads: runner, Store: libraryforumstore.Store{}, Players: i4store.PlayerRootLocker{}, Fence: i5db, Receipts: receipts, Directory: i4store.PlayerDirectoryReader{}, Characters: heroDB}
	dormSvc := appdorm.Service{Timed: heroSvc.Timed, Reads: runner, Heroes: characterstore.LibraryHeroPort{Store: heroDB}, Awakening: apphero.RawAwakeningObservationReader{Heroes: characterstore.Store{}, Births: characterstore.RawAwakeningStore{}}, Owner: dormstore.Store{}, Content: contentDB, Players: i4store.PlayerRootLocker{}, Fence: i5db, Costs: heroMaterialCosts, Values: i5db, EXP: heroSvc, Exchange: i5svc, Receipts: receipts, ReceiptRead: kernelstore.Reader{Queryer: pool}, GluePurchases: dormstore.Store{}, GlueValues: i5svc, GluePrivileges: privileges, Social: dormstore.Store{}, Directory: i4store.TransactionDiscoveryReader{}, Moderation: contentDB, Broadcast: broadcastEmitter}
	bookSvc := appbook.Service{Timed: heroSvc.Timed, Reads: runner, Heroes: characterstore.LibraryHeroPort{Store: heroDB}, Owner: bookstore.Store{}, Content: contentDB, Players: i4store.PlayerRootLocker{}, Fence: i5db, Costs: heroMaterialCosts, Values: i5db, Grants: i5svc, Exchange: i5svc, Receipts: receipts}
	eventCentreSvc := appeventcentre.Service{Timed: heroSvc.Timed, Reads: runner, Owner: eventcentrestore.Store{}, Book: bookSvc, Content: contentDB, Pets: characterstore.Store{}, Players: i4store.PlayerRootLocker{}, Fence: i5db, Costs: heroMaterialCosts, Grants: i5svc, Receipts: receipts, BattleObserver: librarySvc}
	if eventCentreSvc.BattleObserver == nil {
		log.Fatal("I9-11G2 Event Centre board battle observer is not composed")
	}
	bookSvc.MakeInfo = eventCentreSvc
	bookSvc.RecycleInfo = eventCentreSvc
	courseSvc := appcourse.Service{Timed: heroSvc.Timed, Reads: runner, Heroes: characterstore.CourseHeroPort{Store: heroDB}, Owner: coursestore.Store{}, Content: contentDB, Players: i4store.PlayerRootLocker{}, Fence: i5db, Costs: heroMaterialCosts, Values: i5db, Grants: i5svc, Exchange: i5svc, Receipts: receipts, Privileges: privileges}
	inscriptionSvc := appinscription.Service{Timed: heroSvc.Timed, Reads: runner, Heroes: characterstore.InscriptionHeroPort{Store: heroDB, Content: contentDB}, Owner: inscriptionstore.Store{}, Content: contentDB, Players: i4store.PlayerRootLocker{}, Fence: i5db, Values: i5db, ValuePlans: i5svc, Eligibility: characterstore.InscriptionHeroPort{Store: heroDB, Content: contentDB}, Receipts: receipts}
	elementSvc := appelement.Service{Timed: heroSvc.Timed, Reads: runner, Heroes: characterstore.ElementHeroPort{Store: heroDB}, Owner: elementstore.Store{}, Content: contentDB, Players: i4store.PlayerRootLocker{}, Fence: i5db, Values: i5db, Costs: heroMaterialCosts, Grants: i5svc, Exchange: i5svc, Receipts: receipts}
	spiritSvc := appspirit.Service{Mint: domainspirit.V1PreservationPolicy{}, Milestones: domainspirit.V1PreservationPolicy{}, Timed: heroSvc.Timed, Reads: runner, Heroes: characterstore.SpiritHeroPort{Store: heroDB}, Owner: spiritstore.Store{}, Content: contentDB, Players: i4store.PlayerRootLocker{}, Fence: i5db, Values: i5db, Costs: heroMaterialCosts, Receipts: receipts}
	evolutionSvc := appevolution.Service{Values: i5db, Timed: heroSvc.Timed, Reads: runner, Heroes: characterstore.EvolutionHeroPort{Store: heroDB}, Owner: characterstore.EvolutionStore{}, Content: contentDB, Players: i4store.PlayerRootLocker{}, Fence: i5db, Costs: heroMaterialCosts, Receipts: receipts}
	i5svc.Spirits = spiritSvc
	displayService.CatalogExternal = append(displayRoutes,
		playerdisplay.CatalogOriginRoute{Family: "title", First: 100022, Last: 100023, Owner: playerdisplay.ProgressTitleOrigins{Owner: "Library", TitleType: 5, Content: contentDB, Progress: librarySvc}},
		playerdisplay.CatalogOriginRoute{Family: "title", First: 100024, Last: 100025, Owner: playerdisplay.ProgressTitleOrigins{Owner: "BookSkill", TitleType: 6, Content: contentDB, Progress: bookSvc}},
		playerdisplay.CatalogOriginRoute{Family: "title", First: 100026, Last: 100028, Owner: playerdisplay.ProgressTitleOrigins{Owner: "Dormhouse", TitleType: 7, Content: contentDB, Progress: dormSvc}})

	i5svc.Missions = &appi5.MissionMaterializer{Awakening: i5db, Activity: contentDB, Store: i5db, Catalog: contentDB, Observations: missioninputs.Reader{Spending: i5db, Heroes: heroDB, Progression: i5db, Campaigns: campaignstore.Store{}, Books: bookSvc, Privileges: privileges}}
	i5svc.MissionTime = postgres.AuthoritativeTime{Queryer: pool}
	i5svc.MissionFresh = pool
	// ObjectiveFacts holds i5svc by value: compose it after Missions exists, and
	// before heroSvc is copied into SignIn and the dispatchers.
	heroSvc.Facts = appi5.ObjectiveFacts{Owner: i5svc, Open: i5db, Observer: newEventFactObserver()}
	if heroSvc.Facts.Owner.Missions == nil {
		log.Fatal("I9-12 Hero promotion mission facts are not composed")
	}
	i5svc.SignIn = &appi5.SignInRuntime{Store: i5db, Content: contentDB, Heroes: heroSvc, HeroWire: heroproj.StockAwardHero}
	// C17/C18: the Library settling commands emit INTIMACY_IMPROVED through the
	// same objective port as charge/summon, including the Adventure 10002 observer.
	librarySvc.Grants = i5svc
	librarySvc.Exchange = i5svc
	librarySvc.Facts = appi5.ObjectiveFacts{Owner: i5svc, Open: i5db, Observer: appi5.FactObservers{appadventure.Observer{Store: adventurestore.Store{}, Wake: adventureWakeup{}, Favor: librarystore.Store{}}, newEventFactObserver()}}
	rosterProjection := &characterstore.HeroBootstrapProjection{AwakeningPositions: heroSvc.AwakeningPositions, Awakening: heroSvc, Content: contentDB, Library: librarySvc, Dorm: dormSvc, Book: bookSvc, Course: courseSvc, Inscription: inscriptionSvc, Element: elementSvc, Spirit: spiritSvc, Evolution: evolutionSvc}
	librarySvc.Roster = rosterProjection
	achievements := canonicalAchievements(pool, runner, contentDB, i5db, i5svc, librarySvc, achievementOwners{books: bookSvc, courses: courseSvc, inscriptions: inscriptionSvc, dorm: dormSvc, skins: displayService}, txMetrics)
	mentorTimed := appgeneration.TimedRunner{Binder: appgeneration.Binder{Time: postgres.AuthoritativeTime{Queryer: pool}}, Runner: runner}
	socialRelationDB := socialrelationstore.Store{}
	mentorSvc := appmentor.Service{
		Timed:       mentorTimed,
		Players:     i4store.PlayerRootLocker{},
		Store:       mentorstore.Store{},
		Directory:   i4store.TransactionDiscoveryReader{},
		Cards:       socialpresentation.TransactionReader{Display: displayService},
		Friendships: socialrelation.FriendshipEnsurer{Players: i4store.PlayerRootLocker{}, Store: socialRelationDB},
		Backgrounds: librarystore.Store{},
		Functions:   i5db,
		Grants:      i5svc,
		Content:     contentDB,
		Receipts:    receipts,
	}
	petSvc := apppet.Service{Awakening: heroDB, Runner: runner, Timed: petTimed, Store: heroDB, Fencer: i5db, Content: contentDB, Progression: contentDB, Receipts: receipts, ReceiptRead: kernelstore.Reader{Queryer: pool}, Acquisition: petAcquisitionDebit, MaterialCosts: heroMaterialCosts, Scalar: i5CrossOwner, PetExp: petExpDebit, Equipment: contentDB, EquipmentResources: heroEquipmentResources, Promotion: contentDB, PromotionResources: i5svc, StrictRestoration: i5svc, RestorationModifier: characterasset.IdentityRestorationModifier{}, AppearanceStore: heroDB, Appearance: contentDB, AppearanceMutationStore: heroDB, Facts: appi5.ObjectiveFacts{Owner: i5svc, Open: i5db, Observer: newEventFactObserver()}}
	if petSvc.Facts.Owner.Missions == nil {
		log.Fatal("I9-12 Pet feed mission facts are not composed")
	}
	heroSvc.AwakeningEquipment, petSvc.AwakeningEquipment = &i5svc, &i5svc
	i5svc.Awakening.Heroes, i5svc.Awakening.Pets = heroSvc, petSvc
	petEconomyProjection := appi5.ScalarProjector{Runner: runner, Store: i5db, FloorPolicies: contentDB}
	guildPolicyArtifact, err := guildpolicy.LoadBuiltin()
	if err != nil {
		log.Fatalf("I6C Guild policy: %v", err)
	}
	guildPolicy, err := guildpolicybridge.FromBuiltin(guildPolicyArtifact)
	if err != nil {
		log.Fatalf("I6C Guild policy binding: %v", err)
	}
	guildDB := guildstore.Store{Queryer: pool}
	guildSvc := guildcore.Service{
		Timed: appgeneration.TimedRunner{Binder: appgeneration.Binder{Time: postgres.AuthoritativeTime{Queryer: pool}}, Runner: runner},
		Store: guildDB, Fencer: i5db, PlayerRoots: i4store.PlayerRootLocker{},
		Level: i5CrossOwner, Scalar: i5CrossOwner, LevelAndScalar: i5CrossOwner,
		Receipts: receipts, ReceiptRead: kernelstore.Reader{Queryer: pool}, Policy: guildPolicy,
		Notices: postgres.GuildApplyNoticeEmitter{},
	}
	guildView := guildviewread.Reader{Runner: runner}
	teaPolicy, err := guildteapolicy.LoadBuiltin()
	if err != nil {
		log.Fatalf("I9-9A Guild tea policy: %v", err)
	}
	guildTeaSvc := appguildtea.Service{Runner: runner, Store: guildDB, Directory: i4store.PlayerDirectoryReader{}, Content: contentDB,
		Heroes: heroDB, Inventory: i5db, Values: i5svc, Costs: heroMaterialCosts, Facts: appi5.ObjectiveFacts{Owner: i5svc, Open: i5db, Observer: newEventFactObserver()},
		Fence: i5db, Players: i4store.PlayerRootLocker{}, Policy: appguildtea.Policy{RequestsPerDay: teaPolicy.Policy.RequestsPerDay, NormalNeed: teaPolicy.Policy.NormalNeed, SXNeed: teaPolicy.Policy.SXNeed, DonorFriendMedalPerScroll: teaPolicy.Policy.DonorFriendMedalPerScroll}, PartnerMissions: librarySvc}
	vending := appsummon.Mode{Timed: appgeneration.TimedRunner{Binder: appgeneration.Binder{Time: postgres.AuthoritativeTime{Queryer: pool}}, Runner: runner}, Fresh: pool, Store: summonstore.Store{}, Content: contentDB, Fence: i5db,
		Heroes: heroSvc, HeroWire: heroproj.StockAwardHero, Grants: i5svc, Costs: heroMaterialCosts, Facts: appi5.ObjectiveFacts{Owner: i5svc, Open: i5db, Observer: appi5.FactObservers{appadventure.Observer{Store: adventurestore.Store{}, Wake: adventureWakeup{}}, newEventFactObserver()}}, Privileges: privileges, Receipts: kernelstore.Store{}, ReceiptRead: kernelstore.Reader{Queryer: pool}, Broadcast: broadcastEmitter, Achievements: achievements}
	vending.StickDrops = eventWaveE11EStick
	// TRADING_CARD_SUMMON_GRANT_V1 rule 2: the event gachapons 1068 and 1187 pay
	// the same summon_coin rate as Vending, read inside their pull transaction.
	eventWaveE10A1068.TradingCards = vending
	eventAnniversaryGacha.TradingCards = vending
	charge := commerceprivilege.Charge{
		Timed:       appgeneration.TimedRunner{Binder: appgeneration.Binder{Time: postgres.AuthoritativeTime{Queryer: pool}}, Runner: runner},
		Fresh:       pool,
		Fence:       i5db,
		Facts:       appi5.ObjectiveFacts{Owner: i5svc, Open: i5db, Observer: appi5.FactObservers{appadventure.Observer{Store: adventurestore.Store{}, Wake: adventureWakeup{}}, newEventFactObserver()}},
		Store:       commerceprivilegestore.Store{},
		Content:     contentDB,
		EventPacks:  eventWaveE10FRouter,
		Rebate:      eventWaveE8I1ARebate,
		Grants:      i5svc,
		Effects:     appi5.PrivilegeTransitionOwner{Store: i5db, Content: contentDB},
		Directory:   i4store.DirectoryLevelProjection{},
		Receipts:    kernelstore.Store{},
		ReceiptRead: kernelstore.Reader{Queryer: pool},
	}
	heroBootstrap := &characterstore.HeroBootstrapProjection{AwakeningPositions: heroSvc.AwakeningPositions, Awakening: heroSvc, Content: contentDB, Library: librarySvc, Dorm: dormSvc, Book: bookSvc, Course: courseSvc, Inscription: inscriptionSvc, Element: elementSvc, Spirit: spiritSvc, Evolution: evolutionSvc}
	compatService := canonicalCompat(pool, runner, contentDB, i5db)
	owners := topFloorOwners{library: librarySvc, dorm: dormSvc, book: bookSvc, course: courseSvc, inscription: inscriptionSvc, element: elementSvc, spirit: spiritSvc, evolution: evolutionSvc}
	publicStats := canonicalPublicStats(pool, contentDB, owners)
	eventHeroForce.Stats, eventHeroForce.Content = publicStats, contentDB
	heroRecommend := canonicalHeroRecommend(pool, runner, contentDB, owners, publicStats)
	bootstrap := i4store.BootstrapService{
		Runner: runner, Receipts: receipts, ReceiptReader: kernelstore.Reader{Queryer: pool},
		DigestSecret: digestSecret, BearerSecret: bearerSecret, DerivationKeyID: keyID, BearerKeys: bearerKeys,
		BootstrapProfileVersion: "i4-wave-s-v1",
		PersistenceContributors: characterbirth.Contributors(contentstore.Store{Queryer: pool}, privileges, dormBundle.RevisionID()),
		LoginTime:               postgres.AuthoritativeTime{Queryer: pool},
		LoginReconcilers:        []appboot.CharacterLoginReconciler{i4store.PlayerLoginActivity{}, appeventssevenlogin.LoginReconciler{Store: eventSevenLoginOwner, Events: eventSevenLoginOwner, Players: i4store.PlayerRootLocker{}, ExtraActivityIDs: []int64{appeventskitelogin.ActivityID, appeventsnewopenservice.ActivityID, appeventsanniversarygacha.ActivityID, eventwavee8a.SpringLoginActivityID, eventwavee8a.PeaceLoginActivityID, eventwavee8a.SakuraLoginActivityID, eventwavee10a.SpringDialActivityID, eventwavee10a.GashaponActivityID, eventwavee10b.SakuraOutingActivityID, eventwavee10b.NewServerLoginActivityID, eventwavee10b.WufuActivityID}}, socialrecall.LoginReconciler{Owner: socialrecallstore.Store{}, Players: i4store.PlayerRootLocker{}}, appi5.MailExpiryLoginReconciler{Store: i5db}, appi5.SignInBootstrap{Owner: i5svc}, appi5.MissionBootstrap{Owner: i5svc}, appi5.AwakeningBootstrap{Owner: i5svc}, appi5.PetStarterLoginReconciler{Store: i5db, Content: contentDB}, achievementstore.NoticeLoginReconciler{}},
		OperationBinder:         contentstore.Store{},
		DetailContributors:      []appboot.MID1DetailContributor{appdorm.GlueBootstrap{Owner: dormstore.Store{}}, appi5.AwakeningBootstrap{Owner: i5svc}, appi5.SignInBootstrap{Owner: i5svc}, appi5.MissionBootstrap{Owner: i5svc}, commerceprivilege.BootstrapProjection{Provider: privileges}, i5store.BootstrapProjection{Display: displayService, Content: contentstore.Store{Queryer: pool}, Privileges: privileges, MaxHeroColor: maxHeroColorPolicy, Spirit: spiritSvc, BackpackSort: heroDB}, activitystore.BootstrapProjection{Directory: activityDirectory}, guildprojection.BootstrapProjection{}, guildprojection.TeaProjection{}, mentorstore.BootstrapProjection{Service: mentorSvc}, heroBootstrap, librarystore.BootstrapProjection{Service: librarySvc}, bookstore.BootstrapProjection{Service: bookSvc, Content: contentDB}, coursestore.BootstrapProjection{Service: courseSvc, Content: contentDB}, characterstore.PetBootstrapProjection{Content: contentDB}, characterstore.SavedPresetBootstrapProjection{}, conquerstore.BootstrapProjection{Content: contentDB}, campaignWorld, vending, appmarch.Mode{Store: marchstore.Store{}, Roster: heroBootstrap}, apppetcampaign.Mode{Store: petcampaignstore.Store{}}, appgodstrial.Mode{Store: godstrialstore.Store{}}, appworldboss.Mode{Store: worldbossstore.Store{}}, appadventure.Mode{Store: adventurestore.Store{}, Content: contentDB, Functions: i5db, Directory: i4store.PlayerDirectoryReader{}}, appcompat.BootstrapProjection{Store: compatstore.Store{}}, achievementstore.BootstrapProjection{Store: achievementstore.Store{}, Content: contentDB, Active: contentDB}, herorecommendstore.BootstrapProjection{Service: heroRecommend}},
		DirectoryReconciler:     appdir.Reconciler{Source: i5db, Sink: i4store.DirectoryLevelProjection{}},
		SessionHolds:            identitystore.Store{},
	}
	authority := i4store.RealtimeAuthority{Queryer: pool, DigestSecret: digestSecret, BearerSecret: bearerSecret, DerivationKeyID: keyID, BearerKeys: bearerKeys}
	itemsEnergy := stockruntime.NewItemsEnergyComposition(stockruntime.ItemsEnergyDependencies{
		Timed:       heroSvc.Timed,
		Fresh:       pool,
		Content:     contentDB,
		Values:      i5db,
		Privileges:  privileges,
		I5:          i5svc,
		Heroes:      heroSvc,
		Receipts:    receipts,
		ReceiptRead: kernelstore.Reader{Queryer: pool},
		Authority:   authority,
	})
	bootstrap.DetailContributors = append(bootstrap.DetailContributors, itemsEnergy.MID1)
	heroAssets := stockruntime.NewHeroAssetsComposition(stockruntime.HeroAssetsDependencies{
		Timed:       heroSvc.Timed,
		Fresh:       pool,
		Content:     contentDB,
		Values:      i5db,
		Privileges:  privileges,
		I5:          i5svc,
		Receipts:    receipts,
		ReceiptRead: kernelstore.Reader{Queryer: pool},
		Authority:   authority,
	})
	bootstrap.DetailContributors = append(bootstrap.DetailContributors, heroAssets.Bootstrap)
	realtime := apprealtime.Service{
		Authority: authority,
		Guilds:    guildprojection.RealtimeMembership{Queryer: pool},
		Endpoints: stockruntime.StaticEndpoints{Endpoint: apprealtime.Endpoint{Host: host, Port: port}},
	}
	tracker := lobby.NewBootTracker()
	evidenceCfg, evidenceEnabled, err := lobby.EvidenceConfigFromEnv(lobby.ProcessAPI, os.Getenv)
	if err != nil {
		log.Fatalf("invalid Wave-S evidence configuration: %v", err)
	}
	if evidenceEnabled {
		tracker, err = lobby.NewCapturedBootTracker(evidenceCfg)
		if err != nil {
			log.Fatal(err)
		}
		defer func() {
			if err := tracker.Close(); err != nil {
				log.Printf("Wave-S evidence close: %v", err)
			}
		}()
		go func() {
			if err := tracker.RunHealthPulses(ctx, lobby.DefaultEvidenceHealthInterval); err != nil && ctx.Err() == nil {
				log.Printf("Wave-S evidence unhealthy: %v", err)
			}
		}()
	}
	router := httpedge.NewRouter()
	// Every MID is registered through the domain-to-wire deferral adapter, so a
	// typed client-battle deferral reaches the edge without the protocol layer
	// importing the domain (CLIENT_BATTLE_ROUTE_V3 ruling 14).
	mustRegister := func(mid uint16, d httpedge.Dispatcher) {
		if err := router.Register(mid, stockruntime.ClientBattleDeferrals{Next: d}); err != nil {
			log.Fatal(err)
		}
	}
	otaState, err := prepareOTAFiles(ctx, cfg.OTARoot, cfg.PublicEngineURL, runner)
	if err != nil {
		log.Fatalf("%v", err)
	}
	otaReleaseState := otaState.State
	// The stock client hangs without the assets bootstrap, so an open start is
	// refused until one is published; starting closed stays allowed for the
	// maintenance window that publishes it.
	gameListenerOpen, err := parseGameListener(os.Getenv("GXB_GAME_LISTENER"))
	if err != nil {
		log.Fatal(err)
	}
	if refuseOpenWithoutAssets(gameListenerOpen, otaReleaseState) {
		log.Print("refusing to open: no ACTIVE assets release is published; start closed, publish an assets release, then open")
		os.Exit(appotarelease.NoAssetsExitCode)
	}
	otaSettingsFile := otaState.File
	otaSettingsValue := otaState.Settings
	otaLedger := appotarelease.NewLedger(runner, operation.Factory{Clock: clock.System{}}, otastore.LedgerStore{})
	go otaLedger.Run(ctx, 30*time.Second)
	otaServing := &appotarelease.Serving{
		Load:            otaState.Release.ActiveRows,
		Root:            cfg.OTARoot,
		Settings:        otaSettingsValue,
		PublicEngineURL: cfg.PublicEngineURL,
		Ledger:          otaLedger,
	}
	if cfg.OTARoot != "" {
		if err := otaServing.Refresh(ctx); err != nil {
			log.Printf("OTA serving: no release set loaded at boot: %v", err)
		}
	}
	prelogin := stockruntime.PreloginDispatcher{PublicEngineURL: cfg.PublicEngineURL, Tracker: tracker, Updates: otaState.Release, ResourceDownloadURL: otaServing.ResDownloadURL}
	for _, mid := range []uint16{2, 2864, 20480} {
		mustRegister(mid, prelogin)
	}
	energyDispatcher := stockruntime.ItemsEnergyDispatcher{Authority: authority, Service: itemsEnergy.Service}
	mux := http.NewServeMux()
	// The combat route AUTO rings are process-local; the stored overlay and its
	// history stay in PostgreSQL (CLIENT_BATTLE_ROUTE_V3 ruling 4).
	routeSamples := appcombat.NewRouteSamples(time.Now().UTC())
	deviceFailures := appcombat.NewDeviceFailureCache(clock.System{})
	// One process-local bench run store feeds both the harness and the route
	// status evidence the operator page reads.
	benchRuns := appcombat.NewClientBenchRuns(time.Now().UTC())
	otaCommands := appotarelease.Commands{Store: otaReleaseState, Root: cfg.OTARoot, Pins: eventstore.Store{}}
	otaStatus := appotarelease.StatusService{Runner: runner, Operations: operation.Factory{Clock: clock.System{}}, Store: otaReleaseState, Ledger: otastore.Store{}, Live: otaSettingsValue}
	otaReleaseLookup := appotarelease.ReleaseLookup{Store: otaReleaseState}
	operatorAudit := operator.AuditService{Runner: runner, Operations: operation.Factory{Clock: clock.System{}}, Reader: operatorstore.Store{}, AdminReader: auditstore.Store{}}
	backendVersion, gitCommit := buildIdentity()
	operatorCatalogue, err := opcatalogsource.Load(time.Now().UTC())
	if err != nil {
		log.Fatalf("operator catalogue: %v", err)
	}
	heroNames, err := opcatalogsource.LoadHeroNames()
	if err != nil {
		log.Fatalf("hero catalogue: %v", err)
	}
	grantLineCap, err := operatorgrant.LineCapFromEnvironment(os.Getenv("GXB_OPERATOR_GRANT_LINE_CAP"))
	if err != nil {
		log.Fatalf("operator grant cap: %v", err)
	}
	eventsRuns := appeventsrunbuilder.Service{Store: eventstore.Store{}}
	publicationAuto := apppublication.AutoService{
		Store:      publicationstore.Store{},
		Source:     appevents.NoticeSource{Store: eventstore.Store{}, Runs: eventsRuns, Catalogue: operatorCatalogue, Banners: otaServing},
		Servers:    i4store.ServerDirectoryReader{},
		Runner:     runner,
		Operations: operation.Factory{Clock: clock.System{}},
		Clock:      clock.System{}.Now,
	}
	operatorVersion := operator.VersionService{Runner: runner, Operations: operation.Factory{Clock: clock.System{}}, Reader: operatorstore.Store{}, BackendVersion: backendVersion, GitCommit: gitCommit, ContentRevision: &operatorCatalogue.ContentRevision}
	playerReads := operator.PlayerReadService{Runner: runner, Operations: operation.Factory{Clock: clock.System{}}, Directory: i4store.PlayerDirectoryReader{}, Wallet: appi5.OperatorWalletService{Store: i5db, Privileges: privileges}}
	playerInventoryReads := operator.PlayerInventoryService{Runner: runner, Operations: operation.Factory{Clock: clock.System{}}, Directory: i4store.PlayerDirectoryReader{}, Inventory: appi5.OperatorInventoryService{Store: i5db, Content: contentDB, Privileges: privileges}, CatalogueName: func(id string) string {
		if entry, found := operatorCatalogue.Lookup(id); found {
			return entry.Name
		}
		return ""
	}}
	serverReads := operator.ServerReadService{Runner: runner, Operations: operation.Factory{Clock: clock.System{}}, Servers: i4store.ServerDirectoryReader{}, Online: identitystore.Store{}}
	sessionReads := operator.SessionReadService{Runner: runner, Operations: operation.Factory{Clock: clock.System{}}, Sessions: identitystore.Store{}, Players: i4store.PlayerDirectoryReader{}}
	publicationCommands := apppublication.OperatorCommands{Store: publicationstore.Store{}, Notices: publicationAuto}
	publicationReads := apppublication.OperatorRead{Runner: runner, Operations: operation.Factory{Clock: clock.System{}}, Store: publicationstore.Store{}}
	bulkReads := operatorgrant.BulkReadService{Runner: runner, Operations: operation.Factory{Clock: clock.System{}}, Store: operatorstore.Store{}}
	operatorVersionReply := func(ctx context.Context) (any, error) {
		return operatorVersion.Version(ctx)
	}
	logoutCommands := appidentity.LogoutCommands{Store: identitystore.Store{}, DefaultHoldSeconds: appidentity.SessionHoldSecondsTunable()}
	accountsReads := appidentity.AccountsReadService{Runner: runner, Operations: operation.Factory{Clock: clock.System{}}, Store: identitystore.Store{}}
	setPasswordCommands := appidentity.SetPasswordCommands{Store: identitystore.Store{}}
	cloneRoot := os.Getenv("GXB_PLAYER_DATA_ROOT")
	if cloneRoot == "" {
		cloneRoot = "."
	}
	cloneCatalog, cloneCatalogErr := playerdata.LoadCloneCatalog(cloneRoot)
	if cloneCatalogErr != nil {
		log.Printf("accounts.clone: player data catalogue unavailable: %v", cloneCatalogErr)
	}
	cloneService := playerdata.CloneService{Store: playerdatastore.Store{}, Accounts: identitystore.Store{}, Players: i4store.ClonePlayerAllocator{}, Directory: i4store.RestoredDirectoryRebuilder{Canonical: i5store.Store{}, Conquer: conquerstore.Store{}}, Content: contentstore.Store{Queryer: pool}, Catalog: cloneCatalog}
	grantCommands := operatorgrant.Commands{Catalogue: operatorCatalogue, Store: operatorstore.Store{}, Directory: i4store.PlayerDirectoryReader{}, Grants: i5svc, LineCap: grantLineCap}
	mailCommands := operatorgrant.MailCommands{Catalogue: operatorCatalogue, Store: operatorstore.Store{}, Directory: i4store.PlayerDirectoryReader{}, Mail: i5svc, LineCap: grantLineCap}
	redeemCommands := operatorgrant.RedeemCommands{Catalogue: operatorCatalogue, Redeem: i5svc, LineCap: grantLineCap}
	eventHooks, err := appevents.NewHookRegistry(
		domainevents.HookCampaignDropMultiplier,
		domainevents.HookMarchRewardMultiplier,
		domainevents.HookTopFloorDailyMultiplier,
		domainevents.HookWorkplaceSalaryMultiplier,
		domainevents.HookHeroPromotionRefundMultiplier,
		domainevents.HookMissionMealAllDay,
		domainevents.HookHeroSkillDiscount,
		domainevents.HookTrialAttemptsMultiplier,
		domainevents.HookTrialAllOpen,
	)
	if err != nil {
		log.Fatalf("events hook registry: %v", err)
	}
	eventHookQuery := appevents.HookQuery{Registry: eventHooks, Reader: eventstore.Store{}}
	heroSvc.RestorationModifier = apphero.PromotionRefundModifier{Hooks: heroPromotionRefundHooks{Hooks: eventHookQuery}}
	i5svc.Missions.Observations = missioninputs.Reader{Spending: i5db, Heroes: heroDB, Progression: i5db, Campaigns: campaignstore.Store{}, Books: bookSvc, Privileges: privileges, Meals: missionMealHooks{Hooks: eventHookQuery}, Servers: i4store.PlayerDirectoryReader{}}
	shippedDefinitions, err := eventscontent.Definitions()
	if err != nil {
		log.Printf("events shipped definitions: %v", err)
	}
	eventCommands := appevents.Commands{Store: eventstore.Store{}, Coverage: otaServing, Gifts: eventstore.ContentGifts{}, Catalogue: eventstore.ContentCatalogue{}, Hooks: eventHooks, OperatorCatalogue: operatorCatalogue, Heroes: heroNames, Audit: operatorstore.Store{}, DisplayUnsafe: appevents.DisplayUnsafeActivities(displayUnsafeActivities), Content: contentDB, Servers: i4store.ServerDirectoryReader{}, Modules: eventModules, Runs: eventsRuns, RunCoverage: otaServing, Notices: publicationAuto}
	for _, file := range shippedDefinitions {
		eventCommands.Shipped = append(eventCommands.Shipped, appevents.DefinitionFile{Name: file.Name, Body: file.Body})
	}
	syncResults, syncErr := eventCommands.SyncShipped(ctx, runner, operation.Factory{Clock: clock.System{}})
	if syncErr != nil {
		log.Printf("events definition sync: %v", syncErr)
	}
	for _, result := range syncResults {
		if result.Outcome == appevents.SyncUnchanged {
			continue
		}
		if result.Error != "" {
			log.Printf("events definition sync: file=%s activity=%d revision=%d outcome=%s error=%s", result.File, result.ActivityID, result.Revision, result.Outcome, result.Error)
			continue
		}
		log.Printf("events definition sync: file=%s activity=%d revision=%d outcome=%s", result.File, result.ActivityID, result.Revision, result.Outcome)
	}
	eventService := appevents.Service{Runner: runner, Operations: operation.Factory{Clock: clock.System{}}, Store: eventstore.Store{}, Clock: clock.System{}, Servers: i4store.ServerDirectoryReader{}}
	tuningCommands := appcombat.RouteCommands{Store: combatstore.Store{}}
	rechargeTuningCommands := commerceprivilege.RechargeCommands{Store: commerceprivilegestore.Store{}}
	rechargeTuningReads := commerceprivilege.RechargeTuningReadService{Runner: runner, Operations: operation.Factory{Clock: clock.System{}}, Store: commerceprivilegestore.Store{}}
	shopTuningCommands := appshop.TuningCommands{Store: shopstore.Store{}, Content: contentDB}
	shopTuningReads := appshop.TuningReadService{Runner: runner, Operations: operation.Factory{Clock: clock.System{}}, Store: shopstore.Store{}}
	skinShopTuningCommands := appskinshop.TuningCommands{Store: skinshopstore.Store{}}
	skinShopTuningReads := appskinshop.TuningReadService{Runner: runner, Operations: operation.Factory{Clock: clock.System{}}, Store: skinshopstore.Store{}}
	summonTuningCommands := appsummon.TuningCommands{Store: summonstore.Store{}, Content: contentDB}
	summonTuningReads := appsummon.TuningReadService{Runner: runner, Operations: operation.Factory{Clock: clock.System{}}, Store: summonstore.Store{}}
	memoirTuningCommands := appmemoir.TuningCommands{Store: memoirstore.Store{}, Content: contentDB}
	memoirTuningReads := appmemoir.TuningReadService{Runner: runner, Operations: operation.Factory{Clock: clock.System{}}, Store: memoirstore.Store{}}
	itemsenergyTuningCommands := appitemsenergy.TuningCommands{Store: itemsenergystore.Store{}, Content: contentDB}
	itemsenergyTuningReads := appitemsenergy.TuningReadService{Runner: runner, Operations: operation.Factory{Clock: clock.System{}}, Store: itemsenergystore.Store{}}
	mailTuningCommands := appmailtuning.TuningCommands{Store: i5store.Store{}}
	mailTuningReads := appmailtuning.TuningReadService{Runner: runner, Operations: operation.Factory{Clock: clock.System{}}, Store: i5store.Store{}}
	socialexchangeTuningCommands := socialexchange.TuningCommands{Store: socialexchangestore.Store{}, Content: contentDB}
	socialexchangeTuningReads := socialexchange.TuningReadService{Runner: runner, Operations: operation.Factory{Clock: clock.System{}}, Store: socialexchangestore.Store{}}
	socialinviteTuningCommands := socialinvite.TuningCommands{Store: socialinvitestore.Store{}}
	socialinviteTuningReads := socialinvite.TuningReadService{Runner: runner, Operations: operation.Factory{Clock: clock.System{}}, Store: socialinvitestore.Store{}}
	topfloorTuningCommands := apptopfloortuning.TuningCommands{Store: topfloorstore.Store{}}
	topfloorTuningReads := apptopfloortuning.TuningReadService{Runner: runner, Operations: operation.Factory{Clock: clock.System{}}, Store: topfloorstore.Store{}}
	campaignDropTuningCommands := appcampaigndrop.TuningCommands{Store: campaigndropstore.Store{}}
	campaignDropTuningReads := appcampaigndrop.TuningReadService{Runner: runner, Operations: operation.Factory{Clock: clock.System{}}, Store: campaigndropstore.Store{}}
	tuningHandlers := tuningCommands.Handlers()
	for _, overlay := range []map[string]operator.Handler{rechargeTuningCommands.Handlers(), shopTuningCommands.Handlers(), skinShopTuningCommands.Handlers(), summonTuningCommands.Handlers(), memoirTuningCommands.Handlers(), itemsenergyTuningCommands.Handlers(), mailTuningCommands.Handlers(), socialexchangeTuningCommands.Handlers(), socialinviteTuningCommands.Handlers(), topfloorTuningCommands.Handlers(), campaignDropTuningCommands.Handlers()} {
		for name, handler := range overlay {
			tuningHandlers[name] = handler
		}
	}
	tuningReads := map[string]operator.ReadHandler{
		appcombat.ReadRouteStatus:               operatorapi.CombatRouteStatus(appcombat.RouteStatusService{Runner: runner, Operations: operation.Factory{Clock: clock.System{}}, Store: combatstore.Store{}, Samples: routeSamples, Jobs: combatstore.Store{}, Devices: deviceFailures, Bench: benchRuns}),
		appcombat.ReadRouteRevisions:            operatorapi.CombatRouteRevisions(appcombat.RouteRevisionsService{Runner: runner, Operations: operation.Factory{Clock: clock.System{}}, Store: combatstore.Store{}}),
		commerceprivilege.ReadRechargeGet:       operatorapi.RechargeTuningCurrent(rechargeTuningReads),
		commerceprivilege.ReadRechargeStatus:    operatorapi.RechargeTuningCurrent(rechargeTuningReads),
		commerceprivilege.ReadRechargeRevisions: operatorapi.RechargeTuningRevisions(rechargeTuningReads),
		appshop.ReadTuningGet:                   operatorapi.ShopTuningCurrent(shopTuningReads),
		appshop.ReadTuningStatus:                operatorapi.ShopTuningCurrent(shopTuningReads),
		appshop.ReadTuningRevisions:             operatorapi.ShopTuningRevisions(shopTuningReads),
		appskinshop.ReadTuningGet:               operatorapi.SkinShopTuningCurrent(skinShopTuningReads),
		appskinshop.ReadTuningStatus:            operatorapi.SkinShopTuningCurrent(skinShopTuningReads),
		appskinshop.ReadTuningRevisions:         operatorapi.SkinShopTuningRevisions(skinShopTuningReads),
		appskinshop.ReadTuningCatalog:           operatorapi.SkinShopTuningCatalog(skinShopTuningReads),
		appsummon.ReadTuningGet:                 operatorapi.SummonTuningCurrent(summonTuningReads),
		appsummon.ReadTuningStatus:              operatorapi.SummonTuningCurrent(summonTuningReads),
		appsummon.ReadTuningRevisions:           operatorapi.SummonTuningRevisions(summonTuningReads),
		appmemoir.ReadTuningGet:                 operatorapi.MemoirTuningCurrent(memoirTuningReads),
		appmemoir.ReadTuningStatus:              operatorapi.MemoirTuningCurrent(memoirTuningReads),
		appmemoir.ReadTuningRevisions:           operatorapi.MemoirTuningRevisions(memoirTuningReads),
		appitemsenergy.ReadTuningGet:            operatorapi.ItemsEnergyTuningCurrent(itemsenergyTuningReads),
		appitemsenergy.ReadTuningStatus:         operatorapi.ItemsEnergyTuningCurrent(itemsenergyTuningReads),
		appitemsenergy.ReadTuningRevisions:      operatorapi.ItemsEnergyTuningRevisions(itemsenergyTuningReads),
		appmailtuning.ReadTuningGet:             operatorapi.MailTuningCurrent(mailTuningReads),
		appmailtuning.ReadTuningStatus:          operatorapi.MailTuningCurrent(mailTuningReads),
		appmailtuning.ReadTuningRevisions:       operatorapi.MailTuningRevisions(mailTuningReads),
		socialexchange.ReadTuningGet:            operatorapi.SocialExchangeTuningCurrent(socialexchangeTuningReads),
		socialexchange.ReadTuningStatus:         operatorapi.SocialExchangeTuningCurrent(socialexchangeTuningReads),
		socialexchange.ReadTuningRevisions:      operatorapi.SocialExchangeTuningRevisions(socialexchangeTuningReads),
		socialinvite.ReadTuningGet:              operatorapi.SocialInviteTuningCurrent(socialinviteTuningReads),
		socialinvite.ReadTuningStatus:           operatorapi.SocialInviteTuningCurrent(socialinviteTuningReads),
		socialinvite.ReadTuningRevisions:        operatorapi.SocialInviteTuningRevisions(socialinviteTuningReads),
		apptopfloortuning.ReadTuningGet:         operatorapi.TopFloorTuningCurrent(topfloorTuningReads),
		apptopfloortuning.ReadTuningStatus:      operatorapi.TopFloorTuningCurrent(topfloorTuningReads),
		apptopfloortuning.ReadTuningRevisions:   operatorapi.TopFloorTuningRevisions(topfloorTuningReads),
		appcampaigndrop.ReadTuningGet:           operatorapi.CampaignDropTuningCurrent(campaignDropTuningReads),
		appcampaigndrop.ReadTuningStatus:        operatorapi.CampaignDropTuningCurrent(campaignDropTuningReads),
		appcampaigndrop.ReadTuningRevisions:     operatorapi.CampaignDropTuningRevisions(campaignDropTuningReads),
	}
	tuningRevisionReaders := map[string]operator.TuningRevisionReader{
		"combat_route":   tuningRevisionReader(combatstore.Store{}.RouteTuningCurrentTx, func(current appcombat.RouteTuningRevision) int64 { return current.Revision }),
		"recharge":       tuningRevisionReader(commerceprivilegestore.Store{}.RechargeTuningCurrentTx, func(current commerceprivilege.RechargeTuningRevision) int64 { return current.Revision }),
		"shop":           tuningRevisionReader(shopstore.Store{}.TuningRevisionCurrentTx, func(current appshop.TuningRevision) int64 { return current.Revision }),
		"skinshop":       tuningRevisionReader(skinshopstore.Store{}.TuningCurrentTx, func(current appskinshop.TuningRevision) int64 { return current.Revision }),
		"summon":         tuningRevisionReader(summonstore.Store{}.TuningRevisionCurrentTx, func(current appsummon.TuningRevision) int64 { return current.Revision }),
		"memoir":         tuningRevisionReader(memoirstore.Store{}.TuningRevisionCurrentTx, func(current appmemoir.TuningRevision) int64 { return current.Revision }),
		"itemsenergy":    tuningRevisionReader(itemsenergystore.Store{}.TuningRevisionCurrentTx, func(current appitemsenergy.TuningRevision) int64 { return current.Revision }),
		"mail":           tuningRevisionReader(i5store.Store{}.MailTuningRevisionCurrentTx, func(current appmailtuning.TuningRevision) int64 { return current.Revision }),
		"socialexchange": tuningRevisionReader(socialexchangestore.Store{}.TuningRevisionCurrentTx, func(current socialexchange.TuningRevision) int64 { return current.Revision }),
		"socialinvite":   tuningRevisionReader(socialinvitestore.Store{}.TuningRevisionCurrentTx, func(current socialinvite.TuningRevision) int64 { return current.Revision }),
		"topfloor":       tuningRevisionReader(topfloorstore.Store{}.TuningRevisionCurrentTx, func(current apptopfloortuning.TuningRevision) int64 { return current.Revision }),
		"campaigndrop":   tuningRevisionReader(campaigndropstore.Store{}.TuningCurrentTx, func(current appcampaigndrop.TuningRevision) int64 { return current.Revision }),
	}
	// Each per-overlay reset keeps its own post-commit effects; no overlay
	// registers one today, so the composed hook list stays empty.
	tuningResetAll, err := operator.NewTuningResetAll(tuningHandlers, tuningRevisionReaders, nil)
	if err != nil {
		log.Fatalf("operator tuning reset all: %v", err)
	}
	for name, handler := range tuningResetAll.Handlers() {
		tuningHandlers[name] = handler
	}
	tuningModule := bindModule(
		operator.MergeModules([]operator.Module{tuningResetAll.Module()}, []operator.Module{tuningCommands.Module(), rechargeTuningCommands.Module(), shopTuningCommands.Module(), skinShopTuningCommands.Module(), summonTuningCommands.Module(), memoirTuningCommands.Module(), itemsenergyTuningCommands.Module(), mailTuningCommands.Module(), socialexchangeTuningCommands.Module(), socialinviteTuningCommands.Module(), topfloorTuningCommands.Module(), campaignDropTuningCommands.Module()})[0],
		tuningHandlers,
		tuningReads)
	// The L2 phase-timing harness: the run store is process-local (lost on
	// restart), the reference engine is the shared corpus, and delivery goes to
	// the realtime process's loopback bench channel (MID 9902). Absent
	// GXB_REALTIME_BENCH_URL/TOKEN the start command is refused.
	benchCorpus, err := combatcorpus.Load()
	if err != nil {
		log.Fatalf("combat bench corpus: %v", err)
	}
	benchReferences := combatreference.Factory{Corpus: benchCorpus}
	// A configured channel URL must be loopback http before the process serves:
	// the synthetic bench token never leaves this host.
	benchURL := os.Getenv("GXB_REALTIME_BENCH_URL")
	if benchURL != "" {
		if err := benchchannel.ValidateURL(benchURL); err != nil {
			log.Fatalf("combat bench channel refused: %v", err)
		}
	}
	benchChannel := benchchannel.Client{URL: benchURL, Token: os.Getenv("GXB_REALTIME_BENCH_TOKEN"), HTTP: &http.Client{Timeout: 10 * time.Second}}
	// Mismatch evidence lives under the OTA root, the writable data directory
	// this process already owns, so it survives a restart without a migration.
	benchEvidenceRoot := ""
	benchHistoryRoot := ""
	if cfg.OTARoot != "" {
		benchEvidenceRoot = filepath.Join(cfg.OTARoot, "bench-evidence")
		benchHistoryRoot = filepath.Join(cfg.OTARoot, "bench-runs")
	}
	benchEvidence := appcombat.BenchEvidenceStore{Root: benchEvidenceRoot}
	benchRuns.Evidence = benchEvidence
	benchRuns.History = appcombat.BenchHistoryStore{Root: benchHistoryRoot, EvidenceRoot: benchEvidenceRoot}
	benchService := appcombat.ClientBenchService{
		Runner: runner, Store: combatstore.Store{}, Prepare: benchReferences, Resolver: benchReferences,
		Delivery: benchChannel, Directory: i4store.PlayerDirectoryReader{}, Runs: benchRuns, Evidence: benchEvidence,
	}
	benchCommands := appcombat.ClientBenchCommands{Service: benchService}
	benchModule := bindModule(benchCommands.Module(), benchCommands.Handlers(), benchCommands.Reads())
	otaModule := bindModule(otaCommands.Module(),
		map[string]operator.Handler{"ota.settings.set": appotarelease.SettingsSetHandler(otaSettingsFile, otaSettingsValue)},
		map[string]operator.ReadHandler{"ota.status": operatorapi.OTAStatus(otaStatus), "ota.release": operatorapi.OTARelease(otaReleaseLookup)})
	eventsModule := bindModule(eventCommands.Module(), nil,
		map[string]operator.ReadHandler{"events.list": operatorapi.EventsList(eventService), "events.asset_status": operatorapi.EventsAssetStatus()})
	catalogModule := bindModule(operatorcatalog.Module(), nil,
		map[string]operator.ReadHandler{"catalog.search": operatorapi.CatalogSearch(operatorCatalogue)})
	resetCommands := operatorgrant.ResetCommands{Store: operatorstore.Store{}, Directory: i4store.PlayerDirectoryReader{}}
	removeCommands := operatorgrant.RemoveCommands{Catalogue: operatorCatalogue, Directory: i4store.PlayerDirectoryReader{}, Content: contentDB, Stacks: i5svc, Scalars: i5CrossOwner, Temporals: i5svc, Sessions: identitystore.Store{}}
	playerStatsCommands := operatorgrant.PlayerStatsCommands{
		Directory:   i4store.PlayerDirectoryReader{},
		Progression: i5svc,
		VIP: commerceprivilege.OperatorVIPEditor{
			Store:       commerceprivilegestore.Store{},
			Content:     contentDB,
			Effects:     appi5.PrivilegeTransitionOwner{Store: i5db, Content: contentDB},
			Directory:   i4store.DirectoryLevelProjection{},
			Receipts:    receipts,
			ReceiptRead: kernelstore.Reader{Queryer: pool},
		},
	}
	heroCommands := operatorgrant.HeroCommands{Directory: i4store.PlayerDirectoryReader{}, Editor: heroSvc}
	playerHeroReads := operator.PlayerHeroReadService{Runner: runner, Operations: operation.Factory{Clock: clock.System{}}, Directory: i4store.PlayerDirectoryReader{}, Heroes: heroSvc}
	playerCommandHandlers := resetCommands.Handlers()
	playerCommandHandlers["player.rename"] = operator.PlayerRenameHandler(i4store.PlayerDirectoryReader{}, displayService)
	for name, handler := range removeCommands.Handlers() {
		playerCommandHandlers[name] = handler
	}
	for name, handler := range playerStatsCommands.Handlers() {
		playerCommandHandlers[name] = handler
	}
	for name, handler := range heroCommands.Handlers() {
		playerCommandHandlers[name] = handler
	}
	playerModule := bindModule(operator.MergeModules([]operator.Module{operator.PlayerModule()}, []operator.Module{resetCommands.Module(), removeCommands.Module(), playerStatsCommands.Module(), heroCommands.Module()})[0],
		playerCommandHandlers,
		map[string]operator.ReadHandler{"player.find": operatorapi.PlayerFind(playerReads), "player.summary": operatorapi.PlayerSummary(playerReads), "player.inventory": operatorapi.PlayerInventory(playerInventoryReads), "player.heroes": operatorapi.PlayerHeroes(playerHeroReads)})
	accountHandlers := setPasswordCommands.Handlers()
	accountHandlers["accounts.clone"] = operator.CloneAccountHandler(cloneService)
	accountsModule := bindModule(operator.MergeModules([]operator.Module{setPasswordCommands.Module()}, []operator.Module{operator.AccountsModule()})[0],
		accountHandlers,
		map[string]operator.ReadHandler{"accounts.logins": operatorapi.AccountsLogins(accountsReads)})
	serverLifecycle := operator.ServerLifecycleCommands{Store: i4store.ServerDirectoryReader{}, Clock: clock.System{}.Now}
	serverHandlers := serverLifecycle.Handlers()
	serverHandlers["server.rename"] = operator.ServerRenameHandler(i4store.ServerDirectoryReader{})
	serverModule := bindModule(operator.ServerModule(), serverHandlers,
		map[string]operator.ReadHandler{"server.list": operatorapi.ServerList(serverReads)})
	guildListReads := operator.GuildListService{Runner: runner, Operations: operation.Factory{Clock: clock.System{}}, Guilds: guildDB, Names: i4store.PlayerDirectoryReader{}}
	guildModule := bindModule(operator.GuildModule(),
		map[string]operator.Handler{"guild.set_points": operator.GuildSetPointsHandler(guildSvc)},
		map[string]operator.ReadHandler{"guild.list": operatorapi.GuildList(guildListReads)})
	adventureModule := bindModule(operator.AdventureModule(),
		map[string]operator.Handler{"adventure.trigger": operator.AdventureTriggerHandler(adventurestore.Store{}, adventureWakeup{})}, nil)
	worldBossCycleReads := appworldboss.CycleReadService{Runner: runner, Operations: operation.Factory{Clock: clock.System{}}, Store: worldbossstore.Store{}}
	worldBossModule := bindModule(operator.WorldBossModule(),
		map[string]operator.Handler{
			operator.CommandWorldBossSetCycle:     operator.WorldBossSetCycleHandler(appworldboss.Mode{Store: worldbossstore.Store{}}, i4store.ServerDirectoryReader{}, worldbossstore.Store{}),
			operator.CommandWorldBossCycleRestore: operator.WorldBossCycleRestoreHandler(appworldboss.Mode{Store: worldbossstore.Store{}}, i4store.ServerDirectoryReader{}, worldbossstore.Store{}),
		},
		map[string]operator.ReadHandler{operator.ReadWorldBossCycleHistory: operatorapi.WorldBossCycleHistory(worldBossCycleReads)})
	logoutModule := bindModule(logoutCommands.Module(), nil,
		map[string]operator.ReadHandler{"session.online": operatorapi.SessionOnline(sessionReads)})
	publicationModule := bindModule(publicationCommands.Module(), publicationCommands.Handlers(),
		map[string]operator.ReadHandler{"publication.show": operatorapi.PublicationShow(publicationReads)})
	operatorModule := bindModule(operator.OperatorModule(), nil,
		map[string]operator.ReadHandler{"operator.audit.list": operatorapi.AuditList(operatorAudit), operatorgrant.BulkShowRead: operatorapi.BulkShow(bulkReads)})
	redeemModule := bindModule(redeemCommands.Module(), nil,
		map[string]operator.ReadHandler{"redeem.list": operatorapi.RedeemList(appi5.OperatorRedeemRead{Runner: runner, Operations: operation.Factory{Clock: clock.System{}}, Store: i5db})})
	journalCtx, journalCancel := context.WithCancel(context.Background())
	clientLogs, journal, journalDone := startClientLog(ctx, journalCtx, pool, authority, cfg.ClientLogURL, retentionPolicies.RetentionDays, txMetrics, mux, handlerConcurrency("GXB_CLIENT_LOG_MAX_CONCURRENT", 4, poolConnections))
	journalStore := clientlogstore.Store{Pool: pool.Raw()}
	logsReads := appclientlog.LogsReadService{Runner: runner, Operations: operation.Factory{Clock: clock.System{}}, Reader: journalStore}
	logsCommands := appclientlog.LogsCommands{Clearer: journalStore, Flusher: journal}
	logsModule := bindModule(operator.LogsModule(), logsCommands.Handlers(),
		map[string]operator.ReadHandler{
			"logs.timeline": operatorapi.LogsTimeline(logsReads),
			"logs.tail":     operatorapi.LogsTail(logsReads),
		})
	gmCommands := gmquestion.OperatorCommands{Store: gmquestionstore.Store{}}
	gmModule := bindModule(gmCommands.Module(), gmCommands.Handlers(),
		map[string]operator.ReadHandler{
			gmquestion.ReadList: operatorapi.GMList(gmquestion.OperatorReadService{Runner: runner, Operations: operation.Factory{Clock: clock.System{}}, Store: gmquestionstore.Store{}, Directory: i4store.PlayerDirectoryReader{}}),
		})
	// Composition end: every mode owner has registered its rows, so the combat
	// registry is validated and frozen before any request can look a mode up
	// (EVENT_BATTLE_BRIDGE_V1 B1/B2).
	if err := dcombat.FreezeModes(combatresolver.RegisteredTransformIDs()); err != nil {
		log.Fatalf("combat mode registry: %v", err)
	}
	auctionComposition := stockruntime.NewAuctionComposition(stockruntime.AuctionDependencies{
		Timed:       appgeneration.TimedRunner{Binder: appgeneration.Binder{Time: postgres.AuthoritativeTime{Queryer: pool}}, Runner: runner},
		Fresh:       pool,
		Content:     contentDB,
		Values:      i5db,
		Receipts:    receipts,
		ReceiptRead: kernelstore.Reader{Queryer: pool},
		Authority:   authority,
	})
	auctionDispatcher := stockruntime.AuctionDispatcher{Authority: authority, Service: auctionComposition.Service}
	for _, mid := range stockruntime.AuctionMIDs {
		mustRegister(mid, auctionDispatcher)
	}
	auctionCommands := appauction.Commands{Service: auctionComposition.Service, Runner: runner, Operations: operation.Factory{Clock: clock.System{}}}
	auctionModule := bindModule(appauction.Module(), auctionCommands.Handlers(), auctionCommands.Reads())
	modules := []operator.Module{otaModule, tuningModule, benchModule, logoutModule, accountsModule, grantCommands.Module(), mailCommands.Module(), redeemModule, eventsModule, catalogModule, playerModule, serverModule, guildModule, adventureModule, worldBossModule, publicationModule, operatorModule, logsModule, gmModule, auctionModule}
	modules = append(modules, operator.PlannedModules()...)
	registry, err := operator.NewRegistry(modules...)
	if err != nil {
		log.Fatalf("operator modules: %v", err)
	}
	defaultCycle, err := domainevents.ParseCycle(eventscontent.DefaultCycle())
	if err != nil {
		log.Fatalf("events default cycle: %v", err)
	}
	recycleCatalog, err := eventscontent.RecycleCatalog()
	if err != nil {
		log.Fatalf("events recycle catalogue: %v", err)
	}
	recycles, err := appevents.ParseRecycleCatalog(recycleCatalog)
	if err != nil {
		log.Fatalf("events recycle rules: %v", err)
	}
	eventJobs := appevents.Jobs{Runner: runner, Operations: operation.Factory{Clock: clock.System{}}, Store: eventstore.Store{}, Coverage: otaServing, Hooks: eventHooks, Clock: clock.System{}, DefaultCycle: defaultCycle, Servers: i4store.PlayerRootLocker{}, Players: i4store.EventPlayerSource{}, Mail: appi5.SettlementMail{Store: i5db}, Content: contentDB, ClaimGrant: appevents.ChoiceGrant{HeroContent: contentDB, Heroes: heroSvc, Fragments: contentDB, Grants: i5svc, HeroWire: heroproj.StockAwardHero}, Modules: eventModules, Directory: i4store.ServerDirectoryReader{}, Recycles: recycles, Stacks: i5svc, Debits: appi5.MaterialCostDebiter{Store: i5db, Content: contentDB}, Receipts: receipts, FactPurger: eventstore.Store{}, Notices: publicationAuto}
	if err := publicationAuto.ReconcileNotices(ctx); err != nil {
		log.Printf("publication automatic notices at boot: %v", err)
	}
	startEventsJobs(ctx, pool, eventJobs)
	startOperator(ctx, runner, registry.Handlers(), registry.Reads(), registry.Modules(), operatorVersionReply, otaAfterCommit{Root: cfg.OTARoot, RecordSettings: otaState.SettingsSync.Record, Serving: otaServing}, removeItemsAfterCommit{Runner: runner, Operations: operation.Factory{Clock: clock.System{}}, Logout: appidentity.LogoutCommands{Store: identitystore.Store{}, DefaultHoldSeconds: 0}}, tuningResetAll)
	dailyCounterReset := dailyconsume.Service{Store: dailyconsumestore.Store{}, Runner: runner, Receipts: receipts, ReceiptRead: kernelstore.Reader{Queryer: pool}}
	campaignCounterReset := appcampaign.Mode{Timed: appgeneration.TimedRunner{Binder: appgeneration.Binder{Time: postgres.AuthoritativeTime{Queryer: pool}}, Runner: runner}, Store: campaignstore.Store{}, Receipts: receipts, ReceiptRead: kernelstore.Reader{Queryer: pool}}
	resetTimed := appgeneration.TimedRunner{Binder: appgeneration.Binder{Time: postgres.AuthoritativeTime{Queryer: pool}}, Runner: runner}
	resetReceiptRead := kernelstore.Reader{Queryer: pool}
	topFloorCounterReset := apptopfloor.Service{Timed: resetTimed, Store: topfloorstore.Store{}, Content: contentDB, Receipts: receipts, ReceiptRead: resetReceiptRead}
	oneOnOneCounterReset := apponeonone.Service{Timed: resetTimed, Store: oneononestore.Store{}, Content: contentDB, Receipts: receipts, ReceiptRead: resetReceiptRead}
	worldBossCounterReset := appworldboss.Mode{Timed: resetTimed, Store: worldbossstore.Store{}, Receipts: receipts, ReceiptRead: resetReceiptRead}
	illusionCounterReset := appillusion.Mode{Timed: resetTimed, Store: illusionstore.Store{}, Receipts: receipts, ReceiptRead: resetReceiptRead}
	dormGlueCounterReset := appdorm.Service{Timed: resetTimed, GluePurchases: dormstore.Store{}, Receipts: receipts, ReceiptRead: resetReceiptRead}
	arenaCounterReset := apparena.Service{Timed: resetTimed, Store: arenastore.Store{}, Content: contentDB, Receipts: receipts, ReceiptRead: resetReceiptRead}
	summonCounterReset := appsummon.Mode{Timed: resetTimed, Store: summonstore.Store{}, Content: contentDB, Receipts: receipts, ReceiptRead: resetReceiptRead}
	startOperatorBulkJob(ctx, pool, operatorgrant.Applier{Runner: runner, Operations: operation.Factory{Clock: clock.System{}}, Store: operatorstore.Store{}, Grants: i5svc, Mail: i5svc, DailyBuys: dailyCounterReset, CampaignDaily: campaignCounterReset, TopFloor: topFloorCounterReset, OneOnOne: oneOnOneCounterReset, WorldBoss: worldBossCounterReset, Illusion: illusionCounterReset, DormGlue: dormGlueCounterReset, ArenaDaily: arenaCounterReset, SummonFree: summonCounterReset, OccultTickets: i5svc, SkillPoints: i5svc, Catalogue: operatorCatalogue, LineCap: grantLineCap})
	dailyReset := dailyreset.Service{Markers: dailyresetstore.Store{Queryer: pool}, Counters: itemsEnergy.Counters}
	// A playing client talks over this HTTP API, so each authenticated request
	// keeps its identity session inside the operator's presence window. The
	// service's conditional write and the decorator's interval both coalesce it.
	sessionActivity := &stockruntime.SessionActivity{
		Touch: sessionActivityToucher{
			service: appidentity.Service{
				Runner: runner, Store: identitystore.Store{},
				IdleExpiryEnabled: true, ActivityTouchInterval: identity.ActivityTouchCoalesceInterval,
			},
			operations: operation.Factory{Clock: clock.System{}},
		},
		Interval: identity.ActivityTouchCoalesceInterval,
	}
	boot := stockruntime.BootstrapDispatcher{Bootstrap: bootstrap, Tracker: tracker, LogURLs: clientLogs, DailyReset: dailyReset}
	mustRegister(18, boot)
	mustRegister(1, boot)
	// Discovery polls the lobby endpoint too, so it keeps the session alive
	// without the F17/R6 reply decorators that login and bootstrap opt out of.
	mustRegister(192, sessionActivity.Wrap(stockruntime.DiscoveryDispatcher{Realtime: realtime, Tracker: tracker, Reads: runner}))
	// Login and bootstrap carry their own full state; every gameplay MID registered from here gets the F17 keys,
	// the R6 undelivered-reply guard and the identity-activity touch: one decorator chain, resolved before the MID handler runs.
	undeliveredMarks := undeliveredstore.Store{Pool: pool.Raw()}
	replayWindow := envDurationWithin("GXB_UNDELIVERED_REPLAY_WINDOW", 10*time.Minute, time.Minute, 30*time.Minute)
	announcedFunctions := &stockruntime.AnnouncementSessions{}
	router.Wrap = func(d httpedge.Dispatcher) httpedge.Dispatcher {
		return sessionActivity.Wrap(stockruntime.UndeliveredReplay{Next: stockruntime.Decorated{Next: d, DailyReset: dailyReset, PendingFunctions: i5db, Announced: announcedFunctions}, Authority: authority, Marks: undeliveredMarks, Window: replayWindow, Metrics: txMetrics})
	}
	for _, mid := range stockruntime.ItemsEnergyMIDs {
		mustRegister(mid, energyDispatcher)
	}
	heroRecommendD := stockruntime.HeroRecommendDispatcher{Authority: authority, Service: heroRecommend}
	for _, mid := range []uint16{2496, 2497, 2498, 2499} {
		mustRegister(mid, heroRecommendD)
	}
	go runReconcileWithInterval(ctx, pool, &appherorecommend.Reconciler{Service: heroRecommend}, envPositiveDuration("GXB_HERO_RECOMMEND_RECONCILE_INTERVAL", defaultReconcileInterval))
	profileMetrics := canonicalProfileMetrics(contentDB, publicStats, displayService, achievements)
	profileRecords := apppublicprofile.RosterRecords{Heroes: owners.roster(contentDB), Pets: characterstore.PetBootstrapProjection{Content: contentDB}, Awakening: publicStats.Awakening, Conquer: appconquer.Service{Owner: conquerstore.Store{}, Content: contentDB, Heroes: characterstore.Store{Queryer: pool}, Kinds: contentDB, Players: i4store.PlayerRootLocker{}}}
	var profileHistory apppublicprofile.HistoryReader
	// The title origin route copied above never reads metrics.
	boardRanking.Metrics = profileMetrics
	boardRanking.TopForce = profileMetrics
	boardRanking.BloodAwaken = profileMetrics
	boardRanking.Comfort = dormstore.Store{Queryer: pool}
	boardRanking.Occult = occultstore.Store{}
	boardRanking.Presence = presencestore.Store{}
	boardRanking.Login = i4store.PlayerLoginActivity{}
	boardRanking.Servers = i4store.PlayerRootLocker{}
	boardRanking.RefreshPlayers = i4store.PlayerRootLocker{}
	startRankingJobs(ctx, pool, boardRanking)
	rentalPolicy, err := guildrentalpolicy.LoadBuiltin()
	if err != nil {
		log.Fatalf("I9-9B Guild rental policy: %v", err)
	}
	rentalBinding := rentalPolicyBinding(rentalPolicy.Policy)
	rentalSvc, rentalReads := canonicalGuildRental(pool, runner, contentDB, guildDB, i5db, i5svc, privileges, publicStats, heroMaterialCosts, rentalBinding, librarySvc)
	guildSvc.Rental = rentalSvc
	fight, fightReady, err := canonicalCombat(pool, runner, contentDB, owners, rentalSvc, routeSamples, deviceFailures)
	if err != nil {
		log.Fatalf("I7C-5B Combat composition: %v", err)
	}
	// The MID 9901 dispatcher serves the delivery bench from the same
	// process-local store the harness command fills.
	fight.Bench = benchRuns
	eventCentreSvc.Heroes = characterstore.Store{Queryer: pool}
	eventCentreSvc.Levels = i5db
	eventCentreSvc.Stats = publicStats
	eventCentreSvc.Combat = fight
	eventLvbu.Combat, eventLvbu.Directory = fight, i4store.PlayerDirectoryReader{}
	eventWaveE14B.Combat = fight
	// A closed event must still play out and settle the runs it left pending
	// (CLIENT_BATTLE_ROUTE_V3 wave 2a; EVENT_BATTLE_BRIDGE_V1 H5). The shared
	// reconciler starts after the lvbu service has its combat arm: the module
	// holds a pointer, so it sees this assignment.
	go runReconcile(ctx, pool, appevents.ClosedBattleRunReconciler{Modules: eventModules})
	eventZhuge.BattleCounts = librarySvc
	if fightReady {
		eventZhuge.Combat = fight
	}
	rentalRuntime := guildRentalRuntime{Service: rentalSvc, Reads: rentalReads}
	campaignCatalog, err := guildcampaigncatalog.LoadBuiltin()
	if err != nil {
		log.Fatalf("I9-9C Guild Campaign catalog: %v", err)
	}
	campaignPolicy, err := guildcampaignpolicy.LoadBuiltin()
	if err != nil {
		log.Fatalf("I9-9C Guild Campaign policy: %v", err)
	}
	var teamShops appshop.TeamShops
	if fightReady {
		campaignMode, _ := canonicalGuildCampaign(pool, runner, contentDB, guildDB, i5db, i5svc, guildcampaigncontent.Catalog{Installed: campaignCatalog.Catalog}, campaignPolicy.Policy, fight, librarySvc)
		campaignMode.Metrics = txMetrics
		requireGirlsLogObserver("Guild Campaign", campaignMode.BattleCounts)
		guildSvc.Campaign = campaignMode
		campaignD := stockruntime.GuildCampaignDispatcher{Authority: authority, Service: campaignMode}
		for _, mid := range stockruntime.GuildCampaignMIDs {
			if mid == 610 {
				mustRegister(mid, observing(authority, achievements, "GuildCampaign", campaignD))
				continue
			}
			mustRegister(mid, campaignD)
		}
		go runReconcile(ctx, pool, appguildcampaign.Reconciler{Mode: campaignMode})
		teamShops = campaignMode
	}
	shopComposition := stockruntime.NewShopComposition(stockruntime.ShopDependencies{
		Timed:        heroSvc.Timed,
		Fresh:        pool,
		Content:      contentDB,
		Values:       i5db,
		Privileges:   privileges,
		I5:           i5svc,
		Receipts:     receipts,
		ReceiptRead:  kernelstore.Reader{Queryer: pool},
		Authority:    authority,
		TeamShops:    teamShops,
		Achievements: achievements,
		Facts:        appi5.ObjectiveFacts{Owner: i5svc, Open: i5db, Observer: appi5.FactObservers{appadventure.Observer{Store: adventurestore.Store{}, Wake: adventureWakeup{}}, newEventFactObserver()}},
	})
	shopDispatcher := stockruntime.ShopDispatcher{Authority: authority, Service: shopComposition.Service}
	for _, mid := range stockruntime.ShopMIDs {
		mustRegister(mid, shopDispatcher)
	}
	skinShopService := appskinshop.Service{
		Timed:       heroSvc.Timed,
		Fresh:       pool,
		Content:     contentDB,
		Store:       skinshopstore.Store{},
		Fence:       i5db,
		Players:     i4store.PlayerRootLocker{},
		Exchange:    i5svc,
		Grant:       i5svc,
		Scalars:     i5db,
		Balances:    i5db,
		Heroes:      characterstore.Store{},
		Receipts:    receipts,
		ReceiptRead: kernelstore.Reader{Queryer: pool},
	}
	skinShopDispatcher := stockruntime.SkinShopDispatcher{Authority: authority, Service: skinShopService}
	for _, mid := range stockruntime.SkinShopMIDs {
		mustRegister(mid, skinShopDispatcher)
	}
	ranking := stockruntime.RankingDispatcher{Authority: authority, Service: boardRanking, Trophy: achievements, Guilds: guildView}
	// MID 9903 is the L2 phase-timing harness's per-job result; it updates the
	// process-local bench run and never an attempt, so it does not depend on
	// the combat worker being enabled.
	mustRegister(mids.MIDClientBenchUpload, stockruntime.ClientBenchUploadDispatcher{Authority: authority, Service: benchService})
	var roomChat, occultRoomChat, adventureRoomChat stockruntime.RoomChatSender
	if fightReady {
		// MID 9901 is the OTA hook's upload of a client-run battle result
		// (CLIENT_BATTLE_ROUTE_V3 ruling 14); the stock client never sends it.
		mustRegister(mids.MIDClientBattleUpload, stockruntime.ClientBattleUploadDispatcher{Authority: authority, Service: fight})
		sharedRooms := appsharedroom.Service{Timed: appgeneration.TimedRunner{Binder: appgeneration.Binder{Time: postgres.AuthoritativeTime{Queryer: pool}}, Runner: runner},
			Fresh: pool, Store: sharedroomstore.Store{}, Fence: i5db, Players: i4store.PlayerRootLocker{}}
		fight.Inputs.Rooms = stockruntime.NewAdmissionRouter()
		worldBoss := canonicalWorldBoss(pool, runner, contentDB, i5db, i5svc, privileges, fight, librarySvc)
		roomInvites := roominvite.Service{Timed: appgeneration.TimedRunner{Binder: appgeneration.Binder{Time: postgres.AuthoritativeTime{Queryer: pool}}, Runner: runner},
			Players: i4store.PlayerRootLocker{}, Roots: socialrelation.RootService{Store: socialrelationstore.Store{}}, Store: socialinboxstore.Store{},
			Notices: postgres.RoomInviteNoticeListEmitter{Pool: pool, OnError: func(err error) { log.Printf("room invite notice list degraded: %v", err) }},
			Limiter: roominvite.NewSenderRateLimiter(envPositiveDuration("GXB_ROOM_INVITE_SENDER_INTERVAL", roominvite.DefaultSenderInterval), envPositiveInt("GXB_ROOM_INVITE_SENDER_BURST", roominvite.DefaultSenderBurst))}
		illusion := canonicalIllusion(pool, runner, contentDB, i5db, i5svc, privileges, fight, guildDB, sharedRooms, roomInvites, achievements, retentionPolicies.RetentionDays, librarySvc)
		if illusion.BattleObserver == nil {
			log.Fatal("I9-11G2 Illusion battle observer is not composed")
		}
		ranking.Illusion = illusion
		roomChat = illusion
		occultMode := canonicalOccult(pool, runner, contentDB, i5db, i5svc, fight, sharedRooms, roomInvites, retentionPolicies.RetentionDays, librarySvc)
		occultRoomChat = occultMode
		if occultMode.BattleObserver == nil {
			log.Fatal("I9-11G2 Occult battle observer is not composed")
		}
		topFloor := canonicalTopFloor(pool, runner, contentDB, i5db, i5svc, privileges, fight, publicStats, owners, broadcastEmitter, displayService)
		topFloor.DailyHooks = topFloorDailyHooks{Hooks: eventHookQuery}
		memoir := canonicalMemoir(pool, runner, contentDB, i5db, i5svc, heroSvc, fight, topFloor, librarySvc)
		for _, mid := range stockruntime.MemoirMIDs {
			memoirD := stockruntime.MemoirDispatcher{Authority: authority, Service: memoir}
			if mid == 2310 || mid == 2313 {
				mustRegister(mid, observing(authority, achievements, "Memoir", memoirD))
				continue
			}
			mustRegister(mid, memoirD)
		}
		dodgeball := canonicalDodgeball(pool, runner, contentDB, i5db, i5svc, fight, displayService)
		for _, mid := range stockruntime.DodgeballMIDs {
			mustRegister(mid, stockruntime.DodgeballDispatcher{Authority: authority, Service: dodgeball})
		}
		godsTrial := canonicalGodsTrial(pool, runner, contentDB, i5db, i5svc, heroSvc, petSvc, fight, spiritSvc, librarySvc)
		for _, mid := range stockruntime.GodsTrialMIDs {
			mustRegister(mid, stockruntime.GodsTrialDispatcher{Authority: authority, Service: godsTrial})
		}
		petCampaign := canonicalPetCampaign(pool, runner, contentDB, i5db, i5svc, heroSvc, petSvc, fight, librarySvc)
		ranking.PetCampaign = petCampaign
		for _, mid := range stockruntime.PetCampaignMIDs {
			petD := stockruntime.PetCampaignDispatcher{Authority: authority, Service: petCampaign}
			if mid == 820 {
				mustRegister(mid, observing(authority, achievements, "PetCampaign", petD))
				continue
			}
			mustRegister(mid, petD)
		}
		workplace := canonicalWorkplace(pool, runner, contentDB, i5db, i5svc, heroSvc, fight, topFloor, broadcastEmitter, librarySvc)
		workplace.SalaryHooks = workplaceSalaryHooks{Hooks: eventHookQuery}
		if workplace.BattleObserver == nil {
			log.Fatal("I9-11G2 Workplace battle observer is not composed")
		}
		for _, mid := range stockruntime.WorkplaceMIDs {
			mustRegister(mid, observing(authority, achievements, "Hero", stockruntime.WorkplaceDispatcher{Authority: authority, Service: workplace}))
		}

		march := canonicalMarch(pool, runner, contentDB, i5db, i5svc, heroSvc, fight, topFloor, librarySvc, librarySvc)
		march.Rewards = marchRewardHooks{Hooks: eventHookQuery}
		for _, mid := range stockruntime.MarchMIDs {
			mustRegister(mid, observing(authority, achievements, "Hero", stockruntime.MarchDispatcher{Authority: authority, Service: march}))
		}
		ranking.TopFloor = topFloor
		for _, mid := range stockruntime.TopFloorMIDs {
			mustRegister(mid, stockruntime.TopFloorDispatcher{Authority: authority, Service: topFloor})
		}
		for _, mid := range stockruntime.TopFloorTaskMIDs {
			mustRegister(mid, stockruntime.TopFloorTaskDispatcher{Authority: authority, Service: topFloor})
		}
		go runReconcile(ctx, pool, apptopfloor.Reconciler{Service: topFloor})
		oneOnOne := canonicalOneOnOne(pool, runner, contentDB, i5db, i5svc, privileges, fight, owners)
		ranking.OneOnOne = oneOnOne
		for _, mid := range stockruntime.OneOnOneMIDs {
			mustRegister(mid, stockruntime.OneOnOneDispatcher{Authority: authority, Service: oneOnOne})
		}
		go runReconcile(ctx, pool, apponeonone.Reconciler{Service: oneOnOne})
		arena := canonicalArena(pool, runner, contentDB, i5db, i5svc, fight, owners)
		// ARENA_HERO_PICKS_V1: both MID1 key49 and MID49 roster bodies read Arena's
		// season pick count (ledger DL-b024e8a4).
		rosterProjection.SeasonPicks = arena
		heroBootstrap.SeasonPicks = arena
		ranking.Arena = arena
		for _, mid := range stockruntime.ArenaMIDs {
			mustRegister(mid, stockruntime.ArenaDispatcher{Authority: authority, Service: arena})
		}
		for _, mid := range stockruntime.FriendFightMIDs {
			mustRegister(mid, stockruntime.FriendFightDispatcher{Authority: authority, Service: arena})
		}
		for _, mid := range stockruntime.TournamentMIDs {
			tournament := stockruntime.TournamentDispatcher{Authority: authority, Service: arena}
			if mid == 276 {
				tournament.WorldBoss = worldBoss
			}
			mustRegister(mid, tournament)
		}
		go runReconcile(ctx, pool, apparena.Reconciler{Service: arena})
		profileHistory = apppublicprofile.ModeHistory{TopFloor: topFloor, OneOnOne: oneOnOne, Arena: arena, Heroes: fight.Inputs.Heroes}
		league := canonicalLeague(pool, runner, contentDB, i5db, i5svc, fight, owners, displayService)
		for _, mid := range stockruntime.LeagueMIDs {
			mustRegister(mid, stockruntime.LeagueDispatcher{Authority: authority, Service: league})
		}
		go runReconcile(ctx, pool, appleague.Reconciler{Service: league})
		conquer := canonicalConquer(pool, runner, contentDB, i5db, i5svc, privileges, fight, broadcastEmitter, librarySvc)
		campaign := canonicalCampaign(pool, runner, contentDB, i5db, i5svc, heroSvc, fight, librarySvc, campaignDropHooks{Hooks: appevents.HookQuery{Registry: eventHooks, Reader: eventstore.Store{}}, Overlay: campaigndropstore.Store{}})
		campaign.TrialHooks = campaignTrialHooks{Hooks: eventHookQuery}
		campaign.StickDrops = eventWaveE11EStick
		campaign.StarCaps = rentalStarCaps(rentalPolicy.Policy)
		blood := appawakeningbattle.Mode{Timed: heroSvc.Timed, Fresh: pool, Content: contentDB, Fence: i5db, Heroes: heroSvc, Missions: i5svc, Combat: fight, Receipts: receipts, ReceiptRead: kernelstore.Reader{Queryer: pool}, BattleCounts: librarySvc}
		for _, mid := range []uint16{866, 867} {
			mustRegister(mid, stockruntime.AwakeningBloodDispatcher{Authority: authority, Service: blood})
		}
		campaign.StoryHeroes, campaign.Pets, campaign.MaxColor = heroSvc, petSvc, maxHeroColorPolicy
		campaign.StoryWire = heroproj.StockAwardHero
		sharedEnergy := energyDispatcher
		sharedEnergy.Campaign = campaign
		sharedEnergy.Fumo = heroSvc
		for _, mid := range stockruntime.ItemsEnergySharedMIDs {
			mustRegister(mid, sharedEnergy)
		}
		for _, mid := range stockruntime.CampaignMIDs {
			if mid == 28 || mid == 29 {
				continue
			}
			campaignD := stockruntime.CampaignDispatcher{Authority: authority, Service: campaign}
			if mid == 114 {
				mustRegister(mid, observing(authority, achievements, "Campaign", campaignD))
				continue
			}
			mustRegister(mid, campaignD)
		}
		for _, mid := range stockruntime.ConquerMIDs {
			mustRegister(mid, observing(authority, achievements, "Conquer", stockruntime.ConquerDispatcher{Authority: authority, Service: conquer}))
		}
		for _, mid := range stockruntime.WorldBossMIDs {
			mustRegister(mid, stockruntime.WorldBossDispatcher{Authority: authority, Service: worldBoss})
		}
		for _, mid := range stockruntime.IllusionMIDs {
			mustRegister(mid, stockruntime.IllusionDispatcher{Authority: authority, Service: illusion})
		}
		adventureMode := canonicalAdventure(pool, runner, contentDB, i5db, i5svc, fight, adventureOpponents{Arena: arena, TopFloor: topFloor}, sharedRooms, heroSvc, heroproj.StockAwardHero, roomInvites, retentionPolicies.RetentionDays, librarySvc)
		adventureRoomChat = adventureMode
		if adventureMode.BattleObserver == nil {
			log.Fatal("I9-11G2 Adventure battle observer is not composed")
		}
		// 1362 is shared: Illusion answers its own reports, Adventure the co-op ones.
		for _, mid := range stockruntime.IllusionRoomMIDs {
			mustRegister(mid, stockruntime.IllusionRoomDispatcher{Authority: authority, Service: illusion, ReportFallback: adventureMode})
		}
		for _, mid := range stockruntime.OccultMIDs {
			occultD := stockruntime.OccultDispatcher{Authority: authority, Service: occultMode}
			if mid == 2371 || mid == 2372 || mid == 2374 || mid == 2377 {
				mustRegister(mid, observing(authority, achievements, "Occult", occultD))
				continue
			}
			mustRegister(mid, occultD)
		}
		for _, mid := range stockruntime.AdventureMIDs {
			mustRegister(mid, stockruntime.AdventureDispatcher{Authority: authority, Service: adventureMode})
		}
		go runReconcile(ctx, pool, appsharedroom.Reconciler{Service: sharedRooms, AllServers: true, Routes: map[string]string{appillusion.RoomFamily: appillusion.RoomNoticeRoute, appoccult.RoomFamily: appoccult.RoomNoticeRoute, appadventure.RoomFamily: appadventure.RoomNoticeRoute}})
		go runReconcile(ctx, pool, appillusion.Reconciler{Service: illusion})
		go runReconcile(ctx, pool, appworldboss.Reconciler{Service: worldBoss})
		go runReconcile(ctx, pool, appoccult.Reconciler{Service: occultMode})
		go runReconcile(ctx, pool, appadventure.Reconciler{Service: adventureMode})
		requireGirlsLogObserver("Campaign", campaign.BattleCounts)
		requireGirlsLogObserver("Conquer School", conquer.BattleCounts)
		requireGirlsLogObserver("Awakening Battle", blood.BattleCounts)
		requireGirlsLogObserver("World Boss", worldBoss.BattleCounts)
		requireGirlsLogObserver("Memoir", memoir.BattleCounts)
		requireGirlsLogObserver("Gods Trial", godsTrial.BattleCounts)
		requireGirlsLogObserver("Pet Campaign", petCampaign.BattleCounts)
		requireGirlsLogObserver("March", march.BattleCounts)
	} else {
		log.Print("I7C-5B/5C/5D/5E/5F Top Floor, 1 on 1, Arena, Conquer School and Champions League routes not registered: GXB_COMBAT_ENTROPY_KEYS is unset")
	}
	mustRegister(301, ranking)
	mustRegister(121, stockruntime.OperationLogDispatcher{Authority: authority})
	mustRegister(30, stockruntime.FunctionClickDispatcher{Authority: authority})
	lobbyD := stockruntime.LobbyDispatcher{Authority: authority, Tracker: tracker}
	mustRegister(2754, lobbyD)
	mustRegister(3, lobbyD)
	compatD := stockruntime.CompatDispatcher{Authority: authority, Service: compatService}
	for _, mid := range stockruntime.CompatMIDs {
		mustRegister(mid, compatD)
	}
	arenaReportD := stockruntime.ArenaResultDispatcher{Authority: authority}
	for _, mid := range stockruntime.ArenaFightResultMIDs {
		mustRegister(mid, arenaReportD)
	}
	for _, mid := range stockruntime.SummonMIDs {
		mustRegister(mid, stockruntime.SummonDispatcher{Authority: authority, Service: vending})
	}
	lvbuDispatch := stockruntime.LvbuDispatcher{Authority: authority, Service: eventLvbu}
	for _, mid := range stockruntime.LvbuMIDs {
		mustRegister(mid, lvbuDispatch)
	}
	zhugeDispatch := stockruntime.ZhugeDispatcher{Authority: authority, Service: eventZhuge}
	for _, mid := range stockruntime.ZhugeMIDs {
		mustRegister(mid, zhugeDispatch)
	}
	for _, mid := range stockruntime.ChargeMIDs {
		mustRegister(mid, stockruntime.ChargeDispatcher{Authority: authority, Service: charge})
	}
	for _, mid := range stockruntime.HeroSellAwardMIDs {
		mustRegister(mid, stockruntime.HeroSellAwardDispatcher{Authority: authority, Service: itemsEnergy.Service})
	}
	for _, mid := range stockruntime.AchievementMIDs {
		mustRegister(mid, stockruntime.AchievementDispatcher{Authority: authority, Service: achievements})
	}
	socialTimed := appgeneration.TimedRunner{Binder: appgeneration.Binder{Time: postgres.AuthoritativeTime{Queryer: pool}}, Runner: runner}
	questionService := gmquestion.Service{Timed: socialTimed, Fence: i5db, Players: i4store.PlayerRootLocker{}, Owner: gmquestionstore.Store{}, Directory: i4store.TransactionDiscoveryReader{}, Receipts: kernelstore.Store{}, ReceiptReader: kernelstore.Reader{Queryer: pool}}
	questionDispatcher := stockruntime.GMQuestionDispatcher{Authority: authority, Service: questionService}
	mustRegister(4, questionDispatcher)
	mustRegister(5, questionDispatcher)

	publicationDB := publicationstore.Store{}
	if err := publicationDB.CheckSchema(ctx, pool); err != nil {
		log.Fatal(err)
	}
	publicationService := apppublication.Service{Timed: socialTimed, Store: publicationDB, PlayerRoots: i4store.PlayerRootLocker{}, Fence: i5db, Evidence: pool}
	if file := os.Getenv("GXB_PUBLICATION_FILE"); file != "" {
		f, err := os.Open(file)
		if err != nil {
			log.Fatal(err)
		}
		input, err := stockruntime.DecodePublicationInput(f)
		f.Close()
		if err != nil {
			log.Fatal(err)
		}
		op, err := (operation.Factory{Clock: clock.System{}}).New(policy.Set{})
		if err != nil {
			log.Fatal(err)
		}
		if err = publicationService.Install(ctx, op, input); err != nil {
			log.Fatal(err)
		}
	}
	publicationDispatcher := stockruntime.PublicationDispatcher{Authority: authority, Service: publicationService, Tracker: tracker}
	for _, mid := range []uint16{7, 1537, 8193, 8194} {
		mustRegister(mid, publicationDispatcher)
	}
	exchangeService := socialexchange.Service{Timed: socialTimed, Fence: i5db, Players: i4store.PlayerRootLocker{}, Content: contentDB, Settings: socialexchangestore.Store{}, Materials: i5svc, Receipts: kernelstore.Store{}, ReceiptReader: kernelstore.Reader{Queryer: pool}}
	mustRegister(191, stockruntime.SocialExchangeDispatcher{Authority: authority, Service: exchangeService})
	recallTargets := socialrecallstore.TargetReader{Activity: i4store.PlayerLoginActivity{}, Progression: i5db, Roster: characterstore.RosterMetricReader{Store: heroDB, Content: contentDB}, Privilege: privileges, Relations: socialRelationDB}
	recallService := socialrecall.StartService{Timed: socialTimed, Fence: i5db, Content: contentDB, Starter: socialrecall.Starter{Players: i4store.PlayerRootLocker{}, Owner: socialrecallstore.Store{}, Targets: recallTargets}, Projection: socialrecallstore.DoingProjection{Directory: i4store.TransactionDiscoveryReader{}}, Receipts: kernelstore.Store{}, ReceiptReader: kernelstore.Reader{Queryer: pool}}
	mustRegister(193, stockruntime.SocialRecallStartDispatcher{Authority: authority, Service: recallService})
	recallAwarder := socialrecall.Awarder{Players: i4store.PlayerRootLocker{}, Owner: socialrecallstore.Store{}, Content: contentDB, Current: recallTargets, Grants: i5svc}
	recallClaim := socialrecall.ClaimService{Timed: socialTimed, Fence: i5db, Players: i4store.PlayerRootLocker{}, Content: contentDB, Awarder: recallAwarder, Receipts: kernelstore.Store{}, ReceiptReader: kernelstore.Reader{Queryer: pool}}
	mustRegister(194, stockruntime.SocialRecallAwardDispatcher{Authority: authority, Service: recallClaim})
	inviteStore := socialinvitestore.Store{}
	inviteFacts := socialinvitestore.FactsReader{Directory: i4store.TransactionDiscoveryReader{}, Accounts: i4store.PlayerAccounts{}, Progression: i5db, Heroes: characterstore.HeroLevelReader{Store: heroDB}, Privilege: privileges, Servers: i4store.ServerNames{}}
	inviteReader := socialinvitestore.Reader{Owner: inviteStore, Facts: inviteFacts}
	inviteRead := socialinvite.ReadService{Timed: socialTimed, Content: contentDB, Reader: inviteReader}
	inviteBind := socialinvite.BindService{Timed: socialTimed, Fence: i5db, Players: i4store.PlayerRootLocker{}, Owner: inviteStore, Facts: inviteFacts, Receipts: kernelstore.Store{}, ReceiptReader: kernelstore.Reader{Queryer: pool}}
	inviteClaim := socialinvite.ClaimService{Timed: socialTimed, Fence: i5db, Players: i4store.PlayerRootLocker{}, Content: contentDB, Owner: inviteStore, Reader: inviteReader, Grants: i5svc, Settings: inviteStore, Receipts: kernelstore.Store{}, ReceiptReader: kernelstore.Reader{Queryer: pool}}
	for _, mid := range []uint16{384, 385, 386} {
		mustRegister(mid, stockruntime.SocialInviteDispatcher{Authority: authority, Read: inviteRead, Bind: inviteBind, Claim: inviteClaim})
	}
	socialInboxDB := socialinboxstore.Store{}
	socialPresentation := socialpresentation.TransactionReader{Display: displayService}
	socialCommands := socialrelation.Service{Timed: socialTimed, PlayerRoots: i4store.PlayerRootLocker{}, Store: socialRelationDB, Inbox: socialinbox.RelationService{Store: socialInboxDB}, Presentation: socialPresentation}
	giftService := socialgift.Service{Timed: socialTimed, Reads: runner, Store: socialgiftstore.Store{}, Content: contentDB, Players: i4store.PlayerRootLocker{}, Relations: socialRelationDB, Privacy: socialrelation.FriendDMPrivacyProvider{Store: socialRelationDB}, Inbox: socialinbox.GiftService{Store: socialInboxDB}, NoticeEvidence: socialInboxDB, Grants: i5svc, Admission: authority, Fence: i5db, Bond: mentorSvc, ClassInfo: mentorSvc, Facts: newEventFactObserver()}
	socialReads := socialprojection.Service{Gifts: giftService, NoticePages: socialInboxDB, Runner: runner, PlayerRoots: i4store.PlayerRootLocker{}, Relations: socialRelationDB, Inbox: socialInboxDB, Directory: publicpresentation.DiscoveryReader{}, Presentation: socialPresentation, PresentationAt: socialPresentation, Observer: socialPresentation, Recall: socialrecallstore.RecallProjectionReader{Current: recallTargets}, Content: contentDB, ShowGuildInviteNotices: envBool("GXB_SOCIAL_SHOW_GUILD_INVITES")}
	friendDM := frienddm.Service{Timed: socialTimed, Queryer: pool, Store: frienddmstore.Store{}, Players: i4store.PlayerRootLocker{}, Privacy: socialrelation.FriendDMPrivacyProvider{Store: socialRelationDB}, Observer: socialPresentation, Content: contentDB, Entitlement: appi5.EmoticonEntitlementReader{Store: i5db, Content: contentDB}, Owner: presencestore.Store{Queryer: pool}}
	generalDM := generaldm.Service{Timed: socialTimed, Queryer: pool, Store: generaldmstore.Store{}, Bindings: generaldmbindings.Reader{}, Privacy: socialrelation.GeneralDMPrivacyProvider{Store: socialRelationDB}, Players: i4store.PlayerRootLocker{}, Presentation: socialPresentation, Observer: socialPresentation, Owner: presencestore.Store{Queryer: pool}}
	mustRegister(513, stockruntime.GeneralDMDispatcher{Authority: authority, Service: generalDM, Slots: make(chan struct{}, 16), Emitter: postgres.GeneralDMWakeupEmitter{Pool: pool}})
	friendBase := socialfriendbase.Service{FriendDM: friendDM, Projection: socialReads}
	mustRegister(515, stockruntime.FriendDMDispatcher{Authority: authority, Service: friendDM, RoomChat: roomChat,
		OccultRoomChat: occultRoomChat, AdventureRoomChat: adventureRoomChat,
		Emitter: postgres.FriendDMWakeupEmitter{Pool: pool, OnError: func(err error) { log.Printf("friend dm wakeup degraded: %v", err) }}})
	socialDismissal := socialdismiss.Service{Timed: socialTimed, PlayerRoots: i4store.PlayerRootLocker{}, Roots: socialRelationDB, Inbox: socialInboxDB}
	socialDispatcher := stockruntime.SocialDispatcher{Authority: authority, Relations: socialCommands, Projection: friendBase, Dismissal: socialDismissal, Mentor: mentorSvc, Scalar: appi5.ScalarProjector{Runner: runner, Store: i5db, FloorPolicies: contentDB}, Tracker: tracker, Emitter: postgres.SocialWakeupEmitter{Pool: pool, OnError: func(err error) { log.Printf("social wakeup degraded: %v", err) }}}
	giftReload := socialreload.Service{Runner: runner, Relations: socialRelationDB, Inbox: socialInboxDB, Observer: socialPresentation, Gifts: giftService}
	inviteProducer, inviteErr := prepareGuildInvite(ctx, pool, runner, &giftService, &socialReads, &giftReload)
	if inviteErr != nil {
		log.Fatalf("Guild Invite bundle readiness: %v", inviteErr)
	}
	socialReads.Gifts = giftService
	giftReload.Gifts = giftService
	friendBase.Projection = socialReads
	socialDispatcher.Projection = friendBase
	giftGroup, err := stockruntime.PrepareGiftStock(socialDispatcher, giftService, friendBase, giftReload)
	if err != nil {
		log.Fatalf("Gift consumer readiness: %v", err)
	}
	if inviteProducer != nil {
		giftGroup = giftGroup.BindType10Producer(func() { guildSvc.InviteProjection = inviteProducer })
	}
	// Startup preserves the content-owner activation pointer. Only a compatible
	// active catalog enables all Gift surfaces together; relation routes remain.
	giftReadinessCtx, giftReadinessCancel := context.WithTimeout(ctx, 2*time.Second)
	enabledGiftDispatcher, giftReadinessErr := giftGroup.Enable(giftReadinessCtx, pool)
	giftReadinessCancel()
	if giftReadinessErr == nil {
		socialDispatcher = enabledGiftDispatcher
	} else {
		// shortcut: this degraded window lists relation rows only, so room and guild
		// invites stay unseen until the content owner activates the gift group.
		legacyReads := socialReads
		legacyReads.Invites = nil
		legacyReads.PresentationAt = nil
		legacyReads.Gifts = nil
		legacyReads.NoticePages = nil
		socialDispatcher.Projection = socialfriendbase.Service{FriendDM: friendDM, Projection: legacyReads}
		log.Printf("Gift stock group inactive; explicit content-owner activation required: %v", giftReadinessErr)
	}
	if err := stockruntime.RegisterSocialRoutes(router, socialDispatcher); err != nil {
		log.Fatalf("social route assembly: %v", err)
	}
	mentorDispatcher := stockruntime.MentorDispatcher{Authority: authority, Service: mentorSvc}
	for _, mid := range []uint16{1856, 1857, 1858, 1859, 1860, 1861, 1862, 1863} {
		if mid == 1862 {
			mustRegister(mid, observing(authority, achievements, "Mentor", mentorDispatcher))
			continue
		}
		mustRegister(mid, mentorDispatcher)
	}
	practiceD := stockruntime.PracticeDispatcher{Authority: authority, Service: practiceSvc, Tracker: tracker}
	for _, mid := range []uint16{124, 125, 126, 127, 128, 129, 130, 131, 132, 133} {
		mustRegister(mid, practiceD)
	}
	activityD := stockruntime.ActivityDispatcher{Authority: authority, Service: activityRuntime, Reads: runner, Levels: i4store.PlayerDirectoryReader{}}
	for _, mid := range []uint16{229, 234} {
		mustRegister(mid, activityD)
	}
	waveE10G1064LoadD := stockruntime.WaveE10GLoadDispatcher{Activity: activityD, Events: appeventswavee10g.Module(eventWaveE10G1064)}
	waveE10G1186LoadD := stockruntime.WaveE10GLoadDispatcher{Activity: activityD, Events: appeventswavee10g.Module(eventWaveE10G1186)}
	mustRegister(stockruntime.LoadJigsawInfoMID, waveE10G1064LoadD)
	mustRegister(stockruntime.LoadJigsaw2InfoMID, waveE10G1186LoadD)
	waveE10G1064PutD := stockruntime.WaveE10GPutDispatcher{Authority: authority, Service: eventWaveE10G1064}
	waveE10G1186PutD := stockruntime.WaveE10GPutDispatcher{Authority: authority, Service: eventWaveE10G1186}
	mustRegister(stockruntime.PutJigsawMID, waveE10G1064PutD)
	mustRegister(stockruntime.PutJigsaw2MID, waveE10G1186PutD)
	eventClaims, err := appevents.NewClaimService(appevents.ClaimService{
		Runner: runner, Store: eventstore.Store{}, Fence: i5db, Players: i4store.PlayerRootLocker{},
		Levels: i4store.PlayerDirectoryReader{}, Content: contentDB,
		Modules:     eventModules,
		Mutations:   eventMutations,
		ChoiceGrant: appevents.ChoiceGrant{HeroContent: contentDB, Heroes: heroSvc, Fragments: contentDB, Grants: i5svc, HeroWire: heroproj.StockAwardHero},
	})
	if err != nil {
		log.Fatalf("events claim service: %v", err)
	}
	waveE10DD := stockruntime.WaveE10DDispatcher{Authority: authority, Lukang: eventWaveE10D1207, Treasure: eventWaveE10D1220, Contract: eventWaveE10D1223}
	for _, mid := range []uint16{stockruntime.LukangSummonMID, stockruntime.LukangExtraMID, stockruntime.Activity1220SummonMID, stockruntime.ActivityContractTicketMID, stockruntime.ActivityContractSummonMID} {
		mustRegister(mid, waveE10DD)
	}
	waveE11BGift := stockruntime.WaveE11BGiftDispatcher{Authority: authority, Valentine: eventWaveE11B1142, WhiteDay: eventWaveE11B1153}
	for _, mid := range stockruntime.WaveE11BGiftMIDs {
		mustRegister(mid, waveE11BGift)
	}
	waveE11BRank := stockruntime.WaveE11BRankDispatcher{Authority: authority, Valentine: eventWaveE11B1142, WhiteDay: eventWaveE11B1153}
	for _, mid := range stockruntime.WaveE11BRankMIDs {
		mustRegister(mid, waveE11BRank)
	}
	waveE11CD := stockruntime.WaveE11CDispatcher{Authority: authority, Snow: eventWaveE11C1125, Support: eventWaveE11C1129, Party: eventWaveE11C1152}
	for _, mid := range []uint16{stockruntime.SnowBallBuyMID, stockruntime.SnowBallRankMID, stockruntime.DaCallMID, stockruntime.PartyStarAwardMID} {
		mustRegister(mid, waveE11CD)
	}
	waveE11DD := stockruntime.WaveE11DDispatcher{Authority: authority, Decode: eventWaveE11D1171, Scratch: eventWaveE11D1055}
	for _, mid := range []uint16{
		stockruntime.DecodePickMID, stockruntime.DecodeRandomMID, stockruntime.DecodeBuyScoreMID,
		stockruntime.ScratchShuffleMID, stockruntime.ScratchChangeGroupMID, stockruntime.ScratchBuyCoinsMID, stockruntime.ScratchAutoMID,
	} {
		mustRegister(mid, waveE11DD)
	}
	waveE11GWrite := stockruntime.WaveE11GWriteDispatcher{Authority: authority, Red: eventWaveE11G1036, Sakura: eventWaveE11G1051}
	for _, mid := range stockruntime.WaveE11GWriteMIDs {
		mustRegister(mid, waveE11GWrite)
	}
	waveE11GRead := stockruntime.WaveE11GReadDispatcher{Authority: authority, Red: eventWaveE11G1036, Sakura: eventWaveE11G1051}
	for _, mid := range stockruntime.WaveE11GReadMIDs {
		mustRegister(mid, waveE11GRead)
	}
	waveE11GRank := stockruntime.WaveE11GRankDispatcher{Authority: authority, Service: eventWaveE11G1036}
	for _, mid := range stockruntime.WaveE11GRankMIDs {
		mustRegister(mid, waveE11GRank)
	}
	waveE12AGiftD := stockruntime.WaveE12AGiftDispatcher{Authority: authority, Gifts: eventWaveE12A}
	for _, mid := range stockruntime.WaveE12AGiftMIDs {
		mustRegister(mid, waveE12AGiftD)
	}
	waveE12AFriendD := stockruntime.WaveE12AFriendLimitDispatcher{Authority: authority, Gifts: eventWaveE12A}
	for _, mid := range stockruntime.WaveE12AFriendLimitMIDs {
		mustRegister(mid, waveE12AFriendD)
	}
	waveE13CWriteD := stockruntime.WaveE13CWriteDispatcher{Authority: authority, Happy: eventWaveE13C1116, Consume: eventWaveE13C1148, Buy: eventWaveE13C1148}
	for _, mid := range stockruntime.WaveE13CWriteMIDs {
		mustRegister(mid, waveE13CWriteD)
	}
	waveE13CReadD := stockruntime.WaveE13CReadDispatcher{Authority: authority, Happy: eventWaveE13C1116, Consume: eventWaveE13C1148}
	for _, mid := range stockruntime.WaveE13CReadMIDs {
		mustRegister(mid, waveE13CReadD)
	}
	waveE11HD := stockruntime.WaveE11HDispatcher{Authority: authority, Sakura: eventWaveE11H1151, Sakura2: eventWaveE11H1198}
	for _, mid := range []uint16{stockruntime.SakuraWishesAwardMID, stockruntime.SakuraWishesSuperMID, stockruntime.ChestUS2AwardMID, stockruntime.SakuraWishes2SuperMID} {
		mustRegister(mid, waveE11HD)
	}
	waveE12BD := stockruntime.WaveE12BDispatcher{Authority: authority, Balloon: eventWaveE12B}
	for _, mid := range []uint16{
		stockruntime.BalloonDrawPoolMID, stockruntime.BalloonNextPoolMID, stockruntime.BalloonRefreshPoolMID,
		stockruntime.BalloonMissionAwardMID, stockruntime.BalloonBuyMID,
	} {
		mustRegister(mid, waveE12BD)
	}
	eventRewardD := stockruntime.ActivityRewardDispatcher{Authority: authority, Service: eventClaims}
	for _, mid := range stockruntime.ActivityRewardMIDs {
		mustRegister(mid, eventRewardD)
	}
	solarWheelD := stockruntime.SolarWheelDispatcher{Authority: authority, Service: eventSolarwheel}
	for _, mid := range stockruntime.SolarWheelMIDs {
		mustRegister(mid, solarWheelD)
	}
	growthFundD := stockruntime.GrowthFundDispatcher{Authority: authority, Service: eventGrowthFund}
	for _, mid := range stockruntime.GrowthFundMIDs {
		mustRegister(mid, growthFundD)
	}
	monthGiftD := stockruntime.MonthGiftDispatcher{Authority: authority, Service: eventMonthGift}
	for _, mid := range stockruntime.MonthGiftMIDs {
		mustRegister(mid, monthGiftD)
	}
	waterMushroomD := stockruntime.WaterMushroomDispatcher{Authority: authority, Service: eventSmallMonthCard}
	for _, mid := range stockruntime.WaterMushroomMIDs {
		mustRegister(mid, waterMushroomD)
	}
	stoneExchangeD := stockruntime.StoneExchangeDispatcher{Authority: authority, Service: eventStoneExchange}
	for _, mid := range stockruntime.StoneExchangeMIDs {
		mustRegister(mid, stoneExchangeD)
	}
	secretShopD := stockruntime.SecretShopDispatcher{Authority: authority, Service: eventSecretShop}
	for _, mid := range stockruntime.SecretShopMIDs {
		mustRegister(mid, secretShopD)
	}
	academyMarketD := stockruntime.AcademyMarketDispatcher{Authority: authority, Service: eventAcademyMarket}
	for _, mid := range stockruntime.AcademyMarketMIDs {
		mustRegister(mid, academyMarketD)
	}
	moonWheelD := stockruntime.MoonWheelDispatcher{Authority: authority, Service: eventMoonWheel}
	for _, mid := range stockruntime.MoonWheelMIDs {
		mustRegister(mid, moonWheelD)
	}
	flipGiftD := stockruntime.FlipGiftDispatcher{Authority: authority, Consume: eventConsumeGift, Charge: eventChargeGift}
	for _, mid := range stockruntime.FlipGiftMIDs {
		mustRegister(mid, flipGiftD)
	}
	anniversaryGachaD := stockruntime.AnniversaryGachaDispatcher{Authority: authority, Service: eventAnniversaryGacha}
	for _, mid := range stockruntime.AnniversaryGachaMIDs {
		mustRegister(mid, anniversaryGachaD)
	}
	cardMatchD := stockruntime.CardMatchDispatcher{Authority: authority, Service: eventCardMatch}
	for _, mid := range stockruntime.CardMatchMIDs {
		mustRegister(mid, cardMatchD)
	}
	newDateD := stockruntime.NewDateDispatcher{Authority: authority, Service: eventNewDate1107, Second: eventNewDate1126}
	for _, mid := range stockruntime.NewDateMIDs {
		mustRegister(mid, newDateD)
	}
	waveE8G1WishD := stockruntime.WaveE8G1Dispatcher{Authority: authority, Service: eventNewYearBlessing}
	mustRegister(stockruntime.AddNewYearWishMID, waveE8G1WishD)
	mustRegister(stockruntime.GetBulletScreenMID, waveE8G1WishD)
	waveE8G1QuizD := stockruntime.WaveE8G1Dispatcher{Authority: authority, Service: eventTextPaperQuiz}
	mustRegister(stockruntime.TextPaperQuizStartMID, waveE8G1QuizD)
	mustRegister(stockruntime.TextPaperQuizAnswerMID, waveE8G1QuizD)
	waveE8G1CvD := stockruntime.WaveE8G1Dispatcher{Authority: authority, Service: eventCvLink}
	mustRegister(stockruntime.CvLinkAnswerMID, waveE8G1CvD)
	waveE8HD := stockruntime.WaveE8HDispatcher{Authority: authority, Service: eventWaveE8H}
	mustRegister(stockruntime.RecallPlayerSureMID, waveE8HD)
	hotSpring1124D := stockruntime.HotSpringAwardDispatcher{Authority: authority, Service: eventHotSpring1124}
	mustRegister(stockruntime.HotSpring1124AwardMID, hotSpring1124D)
	hotSpring1231D := stockruntime.HotSpringAwardDispatcher{Authority: authority, Service: eventHotSpring1231}
	mustRegister(stockruntime.HotSpring1231AwardMID, hotSpring1231D)
	fundNew1128D := stockruntime.BuyFundNewDispatcher{Authority: authority, Service: eventFundNew1128}
	mustRegister(stockruntime.BuyFundNewMID, fundNew1128D)
	waveE9CFusionD := stockruntime.WaveE9CDispatcher{Authority: authority, Service: eventWaveE9CFusion}
	waveE9CPoolD := stockruntime.WaveE9CDispatcher{Authority: authority, Service: eventWaveE9CPool}
	mustRegister(stockruntime.ExchangeFusionItemMID, waveE9CFusionD)
	mustRegister(stockruntime.ActivityConsumeExchangeMID, waveE9CPoolD)
	waveE10C1106D := stockruntime.WaveE10CDispatcher{Authority: authority, Service: eventWaveE10C1106}
	mustRegister(stockruntime.Activity1106AwardMID, waveE10C1106D)
	waveE10C1206D := stockruntime.WaveE10CDispatcher{Authority: authority, Service: eventWaveE10C1206}
	mustRegister(stockruntime.Activity1206AwardMID, waveE10C1206D)
	waveE10C1137D := stockruntime.WaveE10CDispatcher{Authority: authority, Service: eventWaveE10C1137}
	mustRegister(stockruntime.ActivityAliceBoxMID, waveE10C1137D)
	waveE10ELoveLetterD := stockruntime.WaveE10EDispatcher{Authority: authority, Service: eventWaveE10ELoveLetter}
	for _, mid := range []uint16{stockruntime.LoveLetterRaffleMID, stockruntime.LoveLetterChangeMID, stockruntime.LoveLetterGuaranteeMID} {
		mustRegister(mid, waveE10ELoveLetterD)
	}
	waveE10ESakuraD := stockruntime.WaveE10EDispatcher{Authority: authority, Service: eventWaveE10ESakuraFestival}
	mustRegister(stockruntime.SakuraComposeItemMID, waveE10ESakuraD)
	waveE10HFireworkD := stockruntime.WaveE10HFireworkDispatcher{Authority: authority, Service: eventWaveE10H1075}
	mustRegister(stockruntime.FireworkSendMID, waveE10HFireworkD)
	mustRegister(stockruntime.FireworkTakePhotoMID, waveE10HFireworkD)
	waveE10HYuanxiaoD := stockruntime.WaveE10HYuanxiaoDispatcher{Authority: authority, Service: eventWaveE10H1089}
	mustRegister(stockruntime.YuanxiaoStartCookMID, waveE10HYuanxiaoD)
	mustRegister(stockruntime.YuanxiaoFinishCookMID, waveE10HYuanxiaoD)
	waveE11FD := stockruntime.WaveE11FDispatcher{Authority: authority, GiftPush: eventWaveE11F1222, Tutor: eventWaveE11F1184}
	for _, mid := range stockruntime.WaveE11FWriteMIDs {
		mustRegister(mid, waveE11FD)
	}
	waveE11FReadD := stockruntime.WaveE11FReadDispatcher{Authority: authority, GiftPush: eventWaveE11F1222, Tutor: eventWaveE11F1184}
	for _, mid := range stockruntime.WaveE11FReadMIDs {
		mustRegister(mid, waveE11FReadD)
	}
	waveE11ED := stockruntime.WaveE11EDispatcher{Authority: authority, Star: eventWaveE11EStar, Stick: eventWaveE11EStick}
	for _, mid := range stockruntime.WaveE11EMIDs {
		mustRegister(mid, waveE11ED)
	}
	waveE13AD := stockruntime.WaveE13ADispatcher{Authority: authority, Service: eventWaveE13A}
	for _, mid := range stockruntime.WaveE13AMIDs {
		mustRegister(mid, waveE13AD)
	}
	waveE13BFishingD := stockruntime.WaveE13BFishingDispatcher{Authority: authority, Fishing: eventWaveE13BFishing}
	for _, mid := range []uint16{
		stockruntime.FishingGetInfoMID, stockruntime.FishingStartMID, stockruntime.FishingEndMID,
		stockruntime.FishingChangeRodMID, stockruntime.FishingChangeHookMID, stockruntime.FishingChangeBaitMID,
		stockruntime.FishingBuyItemMID, stockruntime.FishingCollectInfoMID, stockruntime.FishingCollectAwardMID,
	} {
		mustRegister(mid, waveE13BFishingD)
	}
	waveE14AD := stockruntime.WaveE14ADispatcher{Authority: authority, Service: eventWaveE14A}
	for _, mid := range stockruntime.WaveE14AMIDs {
		mustRegister(mid, waveE14AD)
	}
	waveE14BD := stockruntime.WaveE14BDispatcher{Authority: authority, Service: eventWaveE14B}
	for _, mid := range stockruntime.WaveE14BMIDs {
		mustRegister(mid, waveE14BD)
	}
	waveE14DD := stockruntime.WaveE14DDispatcher{Authority: authority, Service: eventWaveE14D}
	for _, mid := range stockruntime.WaveE14DMIDs {
		mustRegister(mid, waveE14DD)
	}
	waveE14CD := stockruntime.WaveE14CDispatcher{Authority: authority, Service: eventWaveE14C}
	for _, mid := range stockruntime.WaveE14CMIDs {
		mustRegister(mid, waveE14CD)
	}
	savedPresetD := stockruntime.SavedPresetDispatcher{Authority: authority, Service: savedPresetSvc}
	mustRegister(1793, savedPresetD)
	bookmarkSvc := apphero.BookmarkService{Timed: heroSvc.Timed, Reads: runner, Store: heroDB, Players: i4store.PlayerRootLocker{}, Fence: i5db, Receipts: receipts}
	skillSvc := apphero.SkillChoiceService{Timed: heroSvc.Timed, Reads: runner, Store: heroDB, Players: i4store.PlayerRootLocker{}, Fence: i5db, Receipts: receipts, Inventory: i5db, Content: contentDB}
	skillLevelSvc := apphero.HeroSkillLevelService{Timed: heroSvc.Timed, Reads: runner, Store: heroDB, Books: bookSvc, Content: contentDB, Players: i4store.PlayerRootLocker{}, Fence: i5db, Receipts: receipts, Resources: i5svc, Points: i5db, Facts: appi5.ObjectiveFacts{Owner: i5svc, Open: i5db, Observer: newEventFactObserver()}, DiscountBasisPoints: 10000}
	skillLevelSvc.SkillDiscountHooks = heroSkillDiscountHooks{Hooks: eventHookQuery}
	heroD := observing(authority, achievements, "Hero", stockruntime.HeroDispatcher{Roster: librarySvc, Skills: skillSvc, SkillLevels: skillLevelSvc, Bookmark: bookmarkSvc, Authority: authority, Service: heroSvc, Appearance: heroSvc, LIVE: heroSvc, Economy: heroEconomyProjection})
	for _, mid := range []uint16{39, 53, 2144, 3116, 49, 51, 52, 54, 55, 57, 58, 59, 60, 61, 62, 63, 67, 68, 69, 88, 89, 304, 305, 2979} {
		mustRegister(mid, heroD)
	}
	heroAssetsDispatcher := stockruntime.HeroAssetsDispatcher{Authority: authority, Service: heroAssets.Service}
	for _, mid := range stockruntime.HeroAssetsMIDs {
		mustRegister(mid, heroAssetsDispatcher)
	}
	evolutionD := stockruntime.EvolutionDispatcher{Authority: authority, Service: evolutionSvc}
	for _, mid := range []uint16{2608, 2609} {
		mustRegister(mid, evolutionD)
	}
	spiritD := stockruntime.SpiritDispatcher{Authority: authority, Service: spiritSvc}
	for _, mid := range []uint16{3089, 3090, 3091, 3094, 3095, 3112, 3113, 3114, 3115} {
		mustRegister(mid, spiritD)
	}

	elementD := stockruntime.ElementDispatcher{Authority: authority, Service: elementSvc}
	for _, mid := range []uint16{2849, 2850, 2851, 2852, 2853} {
		mustRegister(mid, elementD)
	}
	inscriptionD := stockruntime.InscriptionDispatcher{Authority: authority, Service: inscriptionSvc}
	for mid := uint16(1400); mid <= 1407; mid++ {
		mustRegister(mid, observing(authority, achievements, "Inscription", inscriptionD))
	}
	courseD := stockruntime.CourseDispatcher{Authority: authority, Service: courseSvc}
	for _, mid := range []uint16{2128, 2129, 2130, 2131, 2132, 2133, 2134, 2135, 2136, 2137, 2138, 2139, 2140, 2141, 2142, 2500} {
		mustRegister(mid, observing(authority, achievements, "Course", courseD))
	}
	bookD := stockruntime.BookDispatcher{Authority: authority, Service: stockruntime.NewCoalescedBookRead(bookSvc), Tracker: tracker}
	for _, mid := range []uint16{1056, 1057, 1058, 1059, 1060, 1061, 1077, 1078, 1079, 1080} {
		mustRegister(mid, observing(authority, achievements, "Book", bookD))
	}
	composeD := stockruntime.ComposeDispatcher{Authority: authority, Book: stockruntime.NewCoalescedBookRead(bookSvc), Furniture: dormSvc, Awakening: heroSvc, Equipment: heroSvc}
	mustRegister(83, observing(authority, achievements, "Book", composeD))
	eventCentreD := stockruntime.EventCentreDispatcher{Authority: authority, Service: eventCentreSvc}
	for _, mid := range []uint16{1072, 1073, 1074, 1075, 1076, 1081, 1082, 1083, 1084, 1085, 1086, 1087, 1088, 1089, 1090, 1091} {
		mustRegister(mid, eventCentreD)
	}
	dormD := stockruntime.DormDispatcher{Authority: authority, Service: dormSvc}
	for _, mid := range []uint16{1845, 2512, 2513, 2514, 2515, 2516, 2517, 2518, 2519, 2520, 2521, 2522, 2523, 2524, 2525, 2526, 2693, 2694, 2695} {
		mustRegister(mid, observing(authority, achievements, "Dorm", dormD))
	}
	libraryD := stockruntime.LibraryDispatcher{Authority: authority, Service: librarySvc}
	for _, mid := range []uint16{72, 835, 836, 837, 838, 839, 840, 841, 842, 843, 844, 845, 846, 847, 851, 852, 853, 854, 855, 856, 857, 2784, 2785} {
		if mid == 851 {
			mustRegister(mid, observing(authority, achievements, "SchoolStory", libraryD))
			continue
		}
		mustRegister(mid, libraryD)
	}
	forumD := stockruntime.LibraryForumDispatcher{Authority: authority, Service: forumSvc}
	for _, mid := range []uint16{832, 833, 834} {
		mustRegister(mid, forumD)
	}
	petD := observing(authority, achievements, "Pet", stockruntime.PetDispatcher{Authority: authority, Service: petSvc, Economy: petEconomyProjection})
	for _, mid := range []uint16{134, 780, 781, 782, 783, 785, 786, 787, 789, 790, 791, 792, 1893, 1894, 1895} {
		mustRegister(mid, petD)
	}
	guildD := stockruntime.GuildDispatcher{Authority: authority, Core: guildSvc, View: guildView}
	for _, mid := range []uint16{576, 577, 578, 579, 580, 581, 582, 583, 584, 585, 586, 587, 589, 598, 599, 612, 616, 2563, 2564, 2565} {
		mustRegister(mid, guildD)
	}
	teaD := stockruntime.GuildTeaDispatcher{Authority: authority, Service: guildTeaSvc}
	for _, mid := range stockruntime.GuildTeaMIDs {
		mustRegister(mid, teaD)
	}
	mustRegister(stockruntime.GuildWarRedPointMID, stockruntime.GuildWarRedPointDispatcher{Authority: authority})
	rentalD := stockruntime.GuildRentalDispatcher{Authority: authority, Service: rentalRuntime}
	for _, mid := range stockruntime.GuildRentalMIDs {
		mustRegister(mid, rentalD)
	}
	if e := registerGuildBroadcast(ctx, pool, runner, authority, guildDB, i5db, receipts, contentDB, router); e != nil {
		log.Fatalf("Guild broadcast group: %v", e)
	}
	if e := registerProfileFeedback(ctx, pool, runner, authority, receipts, contentDB, router); e != nil {
		log.Fatal(e)
	}
	if e := registerPublicProfile(ctx, pool, runner, authority, receipts, contentDB, profileMetrics, router); e != nil {
		log.Fatalf("PublicProfile startup: %v", e)
	}
	if e := registerPublicProfileReads(ctx, pool, runner, authority, receipts, contentDB, displayService, profileMetrics, profileRecords, profileHistory, router); e != nil {
		log.Fatal(e)
	}
	if e := registerPlayerDisplay(ctx, pool, contentDB, router, stockruntime.PlayerDisplayDispatcher{Authority: authority, Service: displayService}); e != nil {
		log.Fatalf("Player display startup: %v", e)
	}
	i5d := stockruntime.I5Dispatcher{Awakening: i5svc, SignIn: i5svc, Authority: authority, Service: i5svc, Missions: i5svc, BackpackSort: heroDB, SpiritBackpack: stockruntime.SpiritBackpackProjection{Service: spiritSvc, Sort: heroDB}}
	for _, mid := range []uint16{163, 164, 165, 166, 167, 168, 171, 2561, 2737, 2738, 26, 81, 161, 230, 368, 369, 370, 2736, 2865, 2866} {
		mustRegister(mid, i5d)
	}
	for _, mid := range []uint16{160, 169, 170, 352, 353} {
		mustRegister(mid, i5d)
	}
	mediaHandler, err := registerProfileMedia(ctx, pool, runner, authority, receipts, contentDB, router, cfg.ProfileMediaRoot, cfg.ProfileMediaPublicOrigin, handlerConcurrency("GXB_PROFILE_MEDIA_GET_MAX_CONCURRENT", 8, poolConnections))
	if err != nil {
		log.Fatalf("Profile media startup: %v", err)
	}
	// Registered last: a surface MID that already has its owner's dispatcher keeps it.
	for _, mid := range stockruntime.InactiveModeMIDs {
		if _, owned := router.Lookup(mid); !owned {
			mustRegister(mid, stockruntime.InactiveModeDispatcher{Authority: authority})
		}
	}
	admission, err := httpedge.NewAdmission(envPositiveInt("GXB_HTTP_EDGE_MAX_IN_FLIGHT", 1024))
	if err != nil {
		log.Fatal(err)
	}
	// Bodies read at once; each is bounded by limits.Default, so this caps edge memory, not database work (A-047).
	decoding, err := httpedge.NewAdmission(envPositiveInt("GXB_HTTP_EDGE_MAX_DECODING", 1024))
	if err != nil {
		log.Fatal(err)
	}
	h := httpedge.Handler{
		Limits: limits.Default(), Admission: admission, Decoding: decoding,
		Operations: operation.Factory{Clock: clock.System{}}, Router: router, Journal: journal,
		Undelivered: undeliveredMarks, Metrics: txMetrics,
		Conformance: replyconformance.Checker{},
		QueueBudget: time.Duration(envPositiveInt("GXB_HTTP_QUEUE_BUDGET_SECONDS", int(httpedge.DefaultQueueBudget/time.Second))) * time.Second,
		QueueWait:   transactionAdmission,
		Refusals:    routeSamples,
	}
	mux.Handle("/", h)
	if mediaHandler != nil {
		mux.Handle("/profile-media/", mediaHandler)
	}
	if cfg.NoticeMediaRoot != "" {
		mux.Handle("/media/", stockruntime.NoticeMediaGET{Root: cfg.NoticeMediaRoot})
	}
	registerOTARoutes(mux, otaServing)
	if sdkListen := os.Getenv("GXB_SDK_LISTEN"); sdkListen != "" {
		startSDKListener(ctx, sdkListen, appidentity.SDKService{Runner: runner, Store: identitystore.Store{}, DigestSecret: digestSecret, Operations: operation.Factory{Clock: clock.System{}}})
	}
	srv := &http.Server{Addr: cfg.HTTPAddr, Handler: mux, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: limits.StockMultipartHTTPTimeout + 5*time.Second, WriteTimeout: limits.StockMultipartHTTPTimeout + 5*time.Second, IdleTimeout: 60 * time.Second}
	shutdownDone := make(chan struct{})
	go func() {
		defer close(shutdownDone)
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
		journalCancel()
		<-journalDone
	}()
	if !gameListenerOpen {
		log.Printf("game listener closed by GXB_GAME_LISTENER=closed; the operator listener and workers keep running")
		<-ctx.Done()
		<-shutdownDone
		return
	}
	log.Printf("gxb-api listening on %s; advertised realtime=%s:%d", cfg.HTTPAddr, host, port)
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
	<-shutdownDone
}

// startSDKListener binds the product SDK login port on its own listener (G51F
// F3). It shares the process, pool, secrets and shutdown with the game port.
func startSDKListener(ctx context.Context, address string, service appidentity.SDKService) {
	listener, err := net.Listen("tcp", address)
	if err != nil {
		log.Fatalf("sdk listener %s: %v", address, err)
	}
	server := &http.Server{Handler: sdkapi.Handler{Service: service}, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 20 * time.Second, WriteTimeout: 20 * time.Second, IdleTimeout: 60 * time.Second}
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = server.Shutdown(shutdownCtx)
	}()
	go func() {
		log.Printf("gxb-api sdk listening on %s", address)
		if err := server.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Printf("sdk listener stopped: %v", err)
		}
	}()
}

// registerOTARoutes always mounts both routes: with no OTA root the Serving
// answers 404 instead of the edge rejecting the path (finding 9).
func registerOTARoutes(mux *http.ServeMux, serving *appotarelease.Serving) {
	mux.Handle("/updates/", stockruntime.OTAUpdatesGET{Serving: serving})
	mux.Handle("/res/", stockruntime.OTAResGET{Serving: serving})
}

// requireGirlsLogObserver refuses to start a settlement mode whose Girls Log
// battle-count port (I9_11_GIRLS_LOG_V1) was not composed.
func requireGirlsLogObserver(name string, observer any) {
	if observer == nil {
		log.Fatalf("Girls Log battle-count observer is not wired for %s", name)
	}
}

// tuningRevisionReader reads one overlay's current revision through the owner's
// existing current read, inside the caller's transaction.
func tuningRevisionReader[Revision any](read func(context.Context, tx.Queryer, bool) (Revision, bool, error), revision func(Revision) int64) operator.TuningRevisionReader {
	return func(ctx context.Context, queryer tx.Queryer) (int64, error) {
		current, found, readErr := read(ctx, queryer, false)
		if readErr != nil {
			return 0, readErr
		}
		if !found {
			return 0, operator.ErrUnavailable
		}
		return revision(current), nil
	}
}
