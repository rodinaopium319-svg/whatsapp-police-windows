#pragma once
#include <QWidget>
#include <QListWidget>
#include <QLabel>
#include <QLineEdit>
#include <QPushButton>
#include <QProcess>
#include <QMap>
#include <QJsonObject>
#include <QJsonArray>
#include <QTimer>
#include <QPoint>
#include <QPixmap>
#include <QShowEvent>
#include <QMouseEvent>

class MainWindow : public QWidget {
  Q_OBJECT
public:
  explicit MainWindow(QWidget* p = nullptr);
  ~MainWindow() override;
protected:
  void paintEvent(QPaintEvent*) override;
  void showEvent(QShowEvent*) override;
  bool eventFilter(QObject*, QEvent*) override;
private:
  QProcess* proc_ = nullptr;
  QListWidget* list_ = nullptr;
  QListWidget* msgs_ = nullptr;
  QLabel* title_ = nullptr;
  QLabel* codeLabel_ = nullptr;
  QLabel* replyBar_ = nullptr;
  QWidget* replyW_ = nullptr;
  QLineEdit* input_ = nullptr;
  QPushButton* profile_ = nullptr;
  QPushButton* logoutBtn_ = nullptr;
  QPushButton* bgBtn_ = nullptr;
  QPushButton* newCodeBtn_ = nullptr;
  QPushButton* replyX_ = nullptr;

  QPixmap bg_;
  QString meText_;
  QString mode_ = "pair";   // "pair" or "chat"
  QString lastPhone_;
  QString cur_;             // jid of the open chat
  bool curGroup_ = false;
  bool linked_ = false;
  QString replyId_, replySender_, replyText_;
  bool pinned_ = false;

  QMap<QString, bool> isGroup_;
  QMap<QString, QString> names_;

  void startBridge();
  void sendCmd(const QJsonObject& o);
  void onEvent(const QJsonObject& o);
  void setChats(const QJsonArray& a);
  void openChat(const QString& jid);
  void showMessages(const QString& jid, const QJsonArray& a);
  void appendMessage(const QJsonObject& m);
  void submit();
  void applyBg(const QString& f);
  void setReply(QListWidgetItem* it, bool pin);
  void clearReply();
  void showPairPage(const QString& hint);
  void showChatPage();
  static QString senderLabel(const QJsonObject& m);
};
