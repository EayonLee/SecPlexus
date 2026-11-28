-- +goose Up
COMMENT ON COLUMN iam.users.configured IS
  '首次部署创建的内置管理员，不能停用、删除或由其他用户重置密码。本人可修改密码。';

-- +goose Down
COMMENT ON COLUMN iam.users.configured IS
  '配置托管的内置管理员：由启动配置写入，不可删除、停用或在页面改密。';
