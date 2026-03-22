package main

import (
	"fmt"
	"net/http"

	"github.com/gin-gonic/gin"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

// ================== 1. 核心算法：数字转 62 进制 ==================
const base62Chars ="0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ"

func encodeBase62(id int64)string{
	if id == 0{
		return string(base62Chars[0])
	}
	var shortUrl []byte
	for id > 0 {
		remainder := id % 62
		shortUrl = append(shortUrl,base62Chars[remainder])
		id = id /62
	}
	for i, j := 0, len(shortUrl)-1; i<j; i, j = i+1,j-1{
		shortUrl[i],shortUrl[j]=shortUrl[j],shortUrl[i]
	}
	return string(shortUrl)
}

// ================== 2. 数据库模型定义 ==================
// 这就相当于告诉 GORM，帮我在 MySQL 里建一张这样的表
type UrlMap struct{
	ID        int64  `gorm:"primaryKey;autoIncrement"`// 自增ID
	ShortCode string `gorm:"type:varchar(10);uniquerIndex"`// 短码（比如 2Bi）
	LongUrl   string `gorm:"type:varchar(2048);not null"`// 原始长链接
}
// ================== 3. 接收前端 JSON 的结构体 ==================
type ShortenRequest struct{
	LongUrl string `json:"long_url" binding:"required"` // 前端必须传 long_url
}

// ================== 4. 主程序开始 ==================
func main(){
	// 【注意！你需要修改这里】把 root:123456 换成你本机的 MySQL 账号密码
	// short_db 是数据库名字，你得先在 Navicat/DataGrip 里建好这个空数据库！
	dsn := "root:123456@tcp(127.0.0.1:3306)/short_db?charset=utf8mb4&parseTime=True&loc=Local"

	db, err := gorm.Open(mysql.Open(dsn),&gorm.Config{})

	if err != nil {
		panic("数据库连接失败了兄弟！检查一下密码和数据库名字对不对！")
		//panic 的英文意思是“恐慌、惊慌”。在 Go 语言里，一旦代码执行到 panic，当前程序会立刻崩溃、强行停止运行，并打印出括号里的错误信息。
	}
	
	// 自动建表！(如果表不存在，GORM 会按上面的 UrlMap 自动帮你建表)
	db.AutoMigrate(&UrlMap{})

	// 启动 Gin 框架
	r := gin.Default()

	// ================== 接口 1：生成短链接 ==================
	r.POST("api/shorten",func(c *gin.Context) {
		var req ShortenRequest

		// 1. 接收前端发来的 JSON，存到 req 里
		if err := c.ShouldBindBodyWithJSON(&req); err != nil{
			c.JSON(http.StatusBadRequest,gin.H{"error":"参数传错啦！"})
			return
		}

		// 2. 把长链接存进数据库
		urlRecord := UrlMap{LongUrl: req.LongUrl}
		db.Create(&urlRecord)//执行完这句，urlRecord.ID 就会自动变成 MySQL 分配的自增 ID (比如 10000)
		// 3. 把这个 ID 转换成 62 进制的短码
		shortCode := encodeBase62(urlRecord.ID)

		// 4. 把算出来的短码，更新回数据库里
		urlRecord.ShortCode =shortCode
		db.Save(&urlRecord)

		// 5. 拼装成完整的短链接网址，返回给前端
		finalShortUrl := fmt.Sprintf("http://localhost:8080/%s",shortCode)
		c.JSON(http.StatusOK,gin.H{
			"message":   "成功啦！",
			"short_url": finalShortUrl,
		})
	})

	// ================== 接口 2：访问短链接进行跳转 ==================
	r.GET("/:code",func(c *gin.Context) {
		// 1. 获取网址里的短码（比如拿到 2Bi）
		// code := c.Param("code")
		code := c.Param("code")

		// 2. 去数据库里查，这个短码对应的长链接是什么？
		var urlRecord UrlMap
		// result := db.Where("short_code = ?", code).First(&urlRecord)
		result := db.Where("short_code = ?", code).First(&urlRecord)
		// 如果没查到这个短码
		if result.Error != nil {
			c.JSON(http.StatusNotFound,gin.H{"error":"短链接不存在或已失效"})
			return
		}

		// 3. 查到了！执行 302 重定向，让浏览器跳转到长链接
		c.Redirect(http.StatusFound,urlRecord.LongUrl)
	})

	//启动服务，监听 8080 端口
	r.Run(":8080")
}