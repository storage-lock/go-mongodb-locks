package mongodb_locks

import (
	"context"
	"fmt"

	mongodb_storage "github.com/storage-lock/go-mongodb-storage"
	storage_lock "github.com/storage-lock/go-storage-lock"
	storage_lock_factory "github.com/storage-lock/go-storage-lock-factory"
	"go.mongodb.org/mongo-driver/mongo"
)

var clientStorageLockFactoryBeanFactory *storage_lock_factory.StorageLockFactoryBeanFactory[*mongo.Client, *mongo.Client] = storage_lock_factory.NewStorageLockFactoryBeanFactory[*mongo.Client, *mongo.Client]()

// newMongoStorageByClient 指向 mongodb_storage.NewMongoStorage，包级变量以便单测注入构造失败，
// 覆盖 GetOrInit initFunc 的错误分支。
var newMongoStorageByClient = mongodb_storage.NewMongoStorage

func NewMongoLockByClient(ctx context.Context, client *mongo.Client, lockId string) (*storage_lock.StorageLock, error) {
	factory, err := GetMongoLockFactoryByClient(ctx, client)
	if err != nil {
		return nil, err
	}
	return factory.CreateLock(lockId)
}

func NewMongoLockByClientWithOptions(ctx context.Context, client *mongo.Client, options *storage_lock.StorageLockOptions) (*storage_lock.StorageLock, error) {
	factory, err := GetMongoLockFactoryByClient(ctx, client)
	if err != nil {
		return nil, err
	}
	return factory.CreateLockWithOptions(options)
}

func GetMongoLockFactoryByClient(ctx context.Context, client *mongo.Client) (*storage_lock_factory.StorageLockFactory[*mongo.Client], error) {
	if client == nil {
		return nil, fmt.Errorf("client can not nil")
	}
	return clientStorageLockFactoryBeanFactory.GetOrInit(ctx, client, func(ctx context.Context) (*storage_lock_factory.StorageLockFactory[*mongo.Client], error) {
		connectionManager := mongodb_storage.NewMongoConnectionManagerFromClient(client)
		options := mongodb_storage.NewMongoStorageOptions().SetConnectionManager(connectionManager)
		if tp := currentTimeProvider(); tp != nil {
			options.SetTimeProvider(tp)
		}
		storage, err := newMongoStorageByClient(ctx, options)
		if err != nil {
			return nil, err
		}
		factory := storage_lock_factory.NewStorageLockFactory(storage, options.ConnectionManager)
		return factory, nil
	})
}

// GetMongoLockFactoryByClientWithStorageOptions 与 GetMongoLockFactoryByClient 相同，
// 可额外指定底层 MongoStorage 的可选参数（TimeProvider、数据库名、集合名等）。
//
// 注意：工厂按 client 单例缓存，第一次初始化后这些参数不再生效；
// 想换时间源/表名请先 ShutdownAllFactories 再重建。
func GetMongoLockFactoryByClientWithStorageOptions(ctx context.Context, client *mongo.Client, options *mongodb_storage.MongoStorageOptions) (*storage_lock_factory.StorageLockFactory[*mongo.Client], error) {
	if client == nil {
		return nil, fmt.Errorf("client can not nil")
	}
	if options == nil {
		options = mongodb_storage.NewMongoStorageOptions()
	}
	return clientStorageLockFactoryBeanFactory.GetOrInit(ctx, client, func(ctx context.Context) (*storage_lock_factory.StorageLockFactory[*mongo.Client], error) {
		options.SetConnectionManager(mongodb_storage.NewMongoConnectionManagerFromClient(client))
		storage, err := newMongoStorageByClient(ctx, options)
		if err != nil {
			return nil, err
		}
		return storage_lock_factory.NewStorageLockFactory[*mongo.Client](storage, options.ConnectionManager), nil
	})
}

// NewMongoLockByClientWithStorageOptions 从已有客户端 + 底层存储选项 + 锁选项创建锁。
func NewMongoLockByClientWithStorageOptions(ctx context.Context, client *mongo.Client, lockId string, storageOptions *mongodb_storage.MongoStorageOptions, options *storage_lock.StorageLockOptions) (*storage_lock.StorageLock, error) {
	factory, err := GetMongoLockFactoryByClientWithStorageOptions(ctx, client, storageOptions)
	if err != nil {
		return nil, err
	}
	if options == nil {
		return factory.CreateLock(lockId)
	}
	return factory.CreateLockWithOptions(options)
}
