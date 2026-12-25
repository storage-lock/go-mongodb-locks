package mongodb_locks

import (
	"context"
	mongodb_storage "github.com/storage-lock/go-mongodb-storage"
	storage_lock "github.com/storage-lock/go-storage-lock"
	storage_lock_factory "github.com/storage-lock/go-storage-lock-factory"
	"go.mongodb.org/mongo-driver/mongo"
)

var uriStorageLockFactoryBeanFactory *storage_lock_factory.StorageLockFactoryBeanFactory[string, *mongo.Client] = storage_lock_factory.NewStorageLockFactoryBeanFactory[string, *mongo.Client]()

// newMongoStorageByURI 指向 mongodb_storage.NewMongoStorage，包级变量以便单测注入构造失败，
// 覆盖 GetOrInit initFunc 的错误分支。
var newMongoStorageByURI = mongodb_storage.NewMongoStorage

func NewMongoLockByUri(ctx context.Context, uri string, lockId string) (*storage_lock.StorageLock, error) {
	factory, err := GetMongoLockFactoryByUri(ctx, uri)
	if err != nil {
		return nil, err
	}
	return factory.CreateLock(lockId)
}

func NewMongoLockByUriWithOptions(ctx context.Context, uri string, options *storage_lock.StorageLockOptions) (*storage_lock.StorageLock, error) {
	factory, err := GetMongoLockFactoryByUri(ctx, uri)
	if err != nil {
		return nil, err
	}
	return factory.CreateLockWithOptions(options)
}

func GetMongoLockFactoryByUri(ctx context.Context, uri string) (*storage_lock_factory.StorageLockFactory[*mongo.Client], error) {
	return uriStorageLockFactoryBeanFactory.GetOrInit(ctx, uri, func(ctx context.Context) (*storage_lock_factory.StorageLockFactory[*mongo.Client], error) {
		options := mongodb_storage.NewMongoStorageOptionsWithURI(uri)
		if tp := currentTimeProvider(); tp != nil {
			options.SetTimeProvider(tp)
		}
		storage, err := newMongoStorageByURI(ctx, options)
		if err != nil {
			return nil, err
		}
		factory := storage_lock_factory.NewStorageLockFactory(storage, options.ConnectionManager)
		return factory, nil
	})
}

// GetMongoLockFactoryByUriWithStorageOptions 与 GetMongoLockFactoryByUri 相同，
// 可额外指定底层 MongoStorage 的可选参数（TimeProvider、数据库名、集合名等）。
//
// 注意：工厂按 URI 单例缓存，第一次初始化后这些参数不再生效；
// 想换时间源/表名请先 ShutdownAllFactories 再重建。
func GetMongoLockFactoryByUriWithStorageOptions(ctx context.Context, uri string, options *mongodb_storage.MongoStorageOptions) (*storage_lock_factory.StorageLockFactory[*mongo.Client], error) {
	if options == nil {
		options = mongodb_storage.NewMongoStorageOptions()
	}
	return uriStorageLockFactoryBeanFactory.GetOrInit(ctx, uri, func(ctx context.Context) (*storage_lock_factory.StorageLockFactory[*mongo.Client], error) {
		options.SetConnectionManager(mongodb_storage.NewMongoConnectionManagerFromURI(uri))
		storage, err := newMongoStorageByURI(ctx, options)
		if err != nil {
			return nil, err
		}
		return storage_lock_factory.NewStorageLockFactory[*mongo.Client](storage, options.ConnectionManager), nil
	})
}

// NewMongoLockByUriWithStorageOptions 从 URI + 底层存储选项 + 锁选项创建锁。
func NewMongoLockByUriWithStorageOptions(ctx context.Context, uri string, lockId string, storageOptions *mongodb_storage.MongoStorageOptions, options *storage_lock.StorageLockOptions) (*storage_lock.StorageLock, error) {
	factory, err := GetMongoLockFactoryByUriWithStorageOptions(ctx, uri, storageOptions)
	if err != nil {
		return nil, err
	}
	if options == nil {
		return factory.CreateLock(lockId)
	}
	return factory.CreateLockWithOptions(options)
}
