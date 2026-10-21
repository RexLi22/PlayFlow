package account

type Account struct {
	ID       uint   `gorm:"primaryKey" json:"id"`
	Username string `gorm:"type:varchar(255);not null;uniqueIndex" json:"username"`
	//uniqueIndex要求数据库建立唯一索引。两个并发请求即使同时注册相同用户名，也应由数据库保证只有一条记录成功。
	Password string `gorm:"type:varchar(255);not null" json:"-"`
	//json:"-"表示将 Account 编码为 JSON 时，不输出密码字段
	Token string `gorm:"type:text" json:"-"`
}

type CreateAccountRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

type LoginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

type LoginResponse struct {
	Token     string `json:"token"`
	AccountID uint   `json:"account_id"`
	Username  string `json:"username"`
}
