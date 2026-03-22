package main

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

// ================== 1. 全局变量 ==================
var (
	db  *gorm.DB
	rdb *redis.Client
	ctx = context.Background() // Redis 需要用到的上下文
)

// ================== 2. 基础算法与模型 ==================
const base62Chars = "0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ"

func encodeBase62(id int64) string {
	if id == 0 {
		return string(base62Chars[0])
	}
	var shortUrl []byte
	for id > 0 {
		remainder := id % 62
		shortUrl = append(shortUrl, base62Chars[remainder])
		id = id / 62
	}
	for i, j := 0, len(shortUrl)-1; i < j; i, j = i+1, j-1 {
		shortUrl[i], shortUrl[j] = shortUrl[j], shortUrl[i]
	}
	return string(shortUrl)
}

type UrlMap struct {
	ID        int64  `gorm:"primaryKey;autoIncrement"`     //自增ID
	ShortCode string `gorm:"type:varchar(10);uniqueIndex"` // 短码（比如 2Bi）
	LongUrl   string `gorm:"type:varchar(2048);not null"`  //原始长链接
}

type ShortenRequest struct {
	LongURL string `json:"long_url" binding:"required"`
}

// ================== 3. 主程序 ==================
func main() {
	// 1. 初始化 MySQL (记得密码换成你自己的！)
	dsn := "root:123456@tcp(127.0.0.1:3306)/short_db?charset=utf8mb4&parseTime=True&loc=Local"
	var err error
	db, err = gorm.Open(mysql.Open(dsn), &gorm.Config{})
	if err != nil {
		panic("MySQL连不上啦！")
	}
	db.AutoMigrate(&UrlMap{})

	// 2. 初始化 Redis
	rdb = redis.NewClient(&redis.Options{
		Addr:     "localhost:6379", // Redis 默认端口
		Password: "",               // 如果你的 Redis 没密码就留空
		DB:       0,                // 默认使用 0 号数据库
	})
	// 测试一下 Redis 能不能连上
	if _, err := rdb.Ping(ctx).Result(); err != nil {
		panic("Redis连不上啦！你是不是忘了启动 Redis 服务？")
	}
	fmt.Println("MySQL 和 Redis 都连接成功！")

	r := gin.Default()

	// 接口 1：生成短链接 (逻辑基本没变)
	r.POST("/api/shorten", func(c *gin.Context) {
		var req ShortenRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "参数传错啦！"})
			return
		}

		// 2. 把长链接存进数据库
		urlRecord := UrlMap{LongUrl: req.LongURL}
		db.Create(&urlRecord)
		// 3. 把这个 ID 转换成 62 进制的短码
		shortCode := encodeBase62(urlRecord.ID)

		// 4. 把算出来的短码，更新回数据库里
		urlRecord.ShortCode = shortCode
		db.Save(&urlRecord)

		// 5. 拼装成完整的短链接网址，返回给前端
		finalShortUrl := fmt.Sprintf("http://localhost:8080/%s", shortCode)
		c.JSON(http.StatusOK, gin.H{
			"message":   "生成成功！",
			"short_url": finalShortUrl,
		})
	})

	// 接口 2：访问短链接进行跳转 【全场高能：Cache-Aside 旁路缓存模式】
	r.GET("/:code", func(c *gin.Context) {
		code := c.Param("code")

		// 【面试考点1：先查缓存】先去 Redis 里找，有没有这个短码对应的长链接？
		longUrl, err := rdb.Get(ctx, code).Result()

		// 🛡️ 【防御逻辑 1】：判断是不是黑客之前访问过的“空对象”
		if err == nil && longUrl == "NOT_FOUND" {
			fmt.Println(">>> 拦截恶意攻击！直接从 Redis 拒绝！")
			c.JSON(http.StatusNotFound, gin.H{"error": "短链接不存在！(已拦截)"})
			return
		}
		if err == redis.Nil {
			// 意思是：Redis 里没有找到（缓存未命中 Cache Miss）
			fmt.Println(">>> 缓存未命中，去 MySQL 查硬盘...")

			var urlRecord UrlMap
			result := db.Where("short_code = ?", code).First(&urlRecord)

			if result.Error != nil {
				// 🛡️ 【防御逻辑 2：缓存穿透修复】MySQL 里也没有！
				// 赶紧把这个“不存在的码”存进 Redis，只存活 1 分钟！
				rdb.Set(ctx, code, "NOT_FOUND", 1*time.Minute)

				c.JSON(http.StatusNotFound, gin.H{"error": "短链接不存在或已失效！"})
				return
			}
			// 【面试考点2：回写缓存】从 MySQL 查到了，赶紧存一份到 Redis 里！
			// 设置 24 小时过期时间。这样接下来 24 小时内，别人再访问这个短码，就不用查 MySQL 了！
			rdb.Set(ctx, code, urlRecord.LongUrl, 24*time.Hour)

			// 跳转
			c.Redirect(http.StatusFound, urlRecord.LongUrl)
			return
		} else if err != nil {
			// Redis 出了其他故障
			c.JSON(http.StatusInternalServerError, gin.H{"error": "系统缓存异常"})
			return
		}

		// 【面试考点3：缓存命中】如果 err == nil，说明 Redis 里有数据！
		fmt.Println(">>> 缓存命中！直接从 Redis 内存极速返回，根本没理 MySQL！")
		c.Redirect(http.StatusFound, longUrl)

	})

	r.Run(":8080")
}

/*
去 Redis 查 sb999 -> 没找到（缓存未命中）。
去 MySQL 查 sb999 -> 没找到，返回 404。
致命漏洞来了：因为没找到，所以你没有把它存进 Redis。
黑客的下一次请求，依然会穿过 Redis，再次重重地打在 MySQL 上！
结果：10 万并发瞬间击穿 Redis 防线，MySQL 当场暴毙。

破解之法极其简单，简直是四两拨千斤：
如果 MySQL 里查不到，我们也把它存进 Redis！ 只不过存的不是长链接，而是一个特殊标记（比如叫 "NOT_FOUND"），并且设置一个很短的过期时间（比如 1 分钟）。
*/
