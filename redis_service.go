package main

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/go-redis/redis/v8"
)

// RedisClient 封装Redis客户端操作
type RedisClient struct {
	client *redis.Client
}

// ProductPriceHistory 商品价格历史记录
type ProductPriceHistory struct {
	Date  string  `json:"date"`  // 日期，格式：2006-01-02
	Price float64 `json:"price"` // 价格
}

// RedisConfig Redis配置信息
type RedisConfig struct {
	Addr     string `json:"redis_addr"`     // Redis地址，格式：host:port
	Password string `json:"redis_password"` // Redis密码
	DB       int    `json:"redis_db"`       // Redis数据库
}

// NewRedisClient 创建Redis客户端
func NewRedisClient(config RedisConfig) (*RedisClient, error) {
	client := redis.NewClient(&redis.Options{
		Addr:     config.Addr,
		Password: config.Password,
		DB:       config.DB,
	})

	// 测试连接
	ctx := context.Background()
	_, err := client.Ping(ctx).Result()
	if err != nil {
		return nil, fmt.Errorf("Redis连接失败: %v", err)
	}

	return &RedisClient{client: client},
		nil
}

// Close 关闭Redis连接
func (rc *RedisClient) Close() error {
	return rc.client.Close()
}

// GetProductPriceHistory 获取商品的价格历史记录
func (rc *RedisClient) GetProductPriceHistory(productID string) ([]ProductPriceHistory, error) {
	ctx := context.Background()
	key := fmt.Sprintf("product:%s:prices", productID)

	// 获取所有价格历史记录
	values, err := rc.client.LRange(ctx, key, 0, -1).Result()
	if err != nil {
		return nil, err
	}

	// 解析价格历史记录
	history := make([]ProductPriceHistory, 0, len(values))
	for _, value := range values {
		var priceHistory ProductPriceHistory
		if err := json.Unmarshal([]byte(value), &priceHistory); err != nil {
			continue
		}
		history = append(history, priceHistory)
	}

	return history, nil
}

// SaveProductPrice 保存商品的价格记录
func (rc *RedisClient) SaveProductPrice(productID string, price float64) error {
	ctx := context.Background()
	key := fmt.Sprintf("product:%s:prices", productID)
	today := time.Now().Format("2006-01-02")

	// 创建价格历史记录
	priceHistory := ProductPriceHistory{
		Date:  today,
		Price: price,
	}

	// 序列化价格历史记录
	priceData, err := json.Marshal(priceHistory)
	if err != nil {
		return err
	}

	// 检查今天是否已经保存过价格
	history, err := rc.GetProductPriceHistory(productID)
	if err != nil {
		return err
	}

	// 检查是否已存在今天的记录
	hasTodayRecord := false
	var oldPriceData string
	for _, item := range history {
		if item.Date == today {
			hasTodayRecord = true
			// 序列化旧记录用于删除
			oldPriceDataBytes, _ := json.Marshal(item)
			oldPriceData = string(oldPriceDataBytes)
			// 如果价格没有变化，直接返回
			if item.Price == price {
				return nil
			}
			break
		}
	}

	if !hasTodayRecord {
		// 如果不存在今天的记录，则添加
		// 添加到列表末尾
		if err := rc.client.RPush(ctx, key, string(priceData)).Err(); err != nil {
			return err
		}

		// 设置7天过期时间（秒）
		expireTime := 7 * 24 * 60 * 60
		if err := rc.client.Expire(ctx, key, time.Duration(expireTime)*time.Second).Err(); err != nil {
			return err
		}
	} else {
		// 如果已存在今天的记录，并且价格发生了变化，则更新记录
		// 删除旧记录
		if err := rc.client.LRem(ctx, key, 1, oldPriceData).Err(); err != nil {
			fmt.Printf("删除旧价格记录失败: %v\n", err)
		}
		// 添加新记录
		if err := rc.client.RPush(ctx, key, string(priceData)).Err(); err != nil {
			return err
		}
	}

	return nil
}

// CleanupOldPrices 清理超过7天的价格记录
func (rc *RedisClient) CleanupOldPrices() error {
	ctx := context.Background()

	// 查找所有商品价格记录的键
	keys, err := rc.client.Keys(ctx, "product:*:prices").Result()
	if err != nil {
		return err
	}

	for _, key := range keys {
		// 获取所有历史记录
		values, err := rc.client.LRange(ctx, key, 0, -1).Result()
		if err != nil {
			continue
		}

		// 过滤出7天内的记录
		sevenDaysAgo := time.Now().AddDate(0, 0, -7)
		validRecords := make([]string, 0)

		for _, value := range values {
			var priceHistory ProductPriceHistory
			if err := json.Unmarshal([]byte(value), &priceHistory); err != nil {
				continue
			}

			// 解析日期
			date, err := time.Parse("2006-01-02", priceHistory.Date)
			if err != nil {
				continue
			}

			// 保留7天内的记录
			if date.After(sevenDaysAgo) {
				validRecords = append(validRecords, value)
			}
		}

		// 如果有记录需要保留，重新设置列表
		if len(validRecords) > 0 {
			// 删除旧记录
			if err := rc.client.Del(ctx, key).Err(); err != nil {
				continue
			}

			// 添加有效记录
			for _, record := range validRecords {
				if err := rc.client.RPush(ctx, key, record).Err(); err != nil {
					continue
				}
			}

			// 重新设置过期时间
			expireTime := 7 * 24 * 60 * 60
			if err := rc.client.Expire(ctx, key, time.Duration(expireTime)*time.Second).Err(); err != nil {
				continue
			}
		} else {
			// 如果没有有效记录，删除该键
			if err := rc.client.Del(ctx, key).Err(); err != nil {
				continue
			}
		}
	}

	return nil
}
