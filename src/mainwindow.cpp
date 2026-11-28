#include "mainwindow.h"
#include <QPainter>
#include <QHBoxLayout>
#include <QVBoxLayout>
#include <QJsonDocument>
#include <QJsonArray>
#include <QDateTime>
#include <QFileDialog>
#include <QSettings>
#include <QImage>
#include <QMessageBox>
#include <QApplication>
#include <QStandardPaths>
#include <QDir>
#include <QFile>
#include <QMenu>
#include <QIcon>
#include <QCursor>
#include <QRegularExpression>
#include <QAction>
#ifdef _WIN32
#include <windows.h>
#include <dwmapi.h>
#endif

MainWindow::MainWindow(QWidget* p) : QWidget(p) {
  setWindowTitle("WhatsApp Police");
  setWindowIcon(QIcon(":/icon.png"));
  resize(900, 620);
  setAttribute(Qt::WA_TranslucentBackground);

  QString sv = QSettings().value("bg").toString();
  if (!sv.isEmpty()) bg_ = QPixmap(sv);

  setStyleSheet("QListWidget{color:#eee;background:rgba(8,8,8,150);border:0;font-size:14px}"
    "QListWidget::item{padding:10px}QListWidget::item:selected{background:#3a3a3a;color:#fff}"
    "QLabel#t{background:rgba(0,0,0,220);color:#fff;font-weight:bold;padding:12px;font-size:15px}"
    "QListWidget#m{color:#eee;background:rgba(0,0,0,70);border:0;font-size:14px;outline:0}QListWidget#m::item{padding:6px;margin:3px 40px;border-radius:6px}"
    "QLabel#r{background:rgba(28,28,28,235);color:#ddd;padding:6px 12px}"
    "QLabel#code{background:rgba(0,0,0,220);color:#25d366;font-weight:bold;padding:28px;font-size:38px}"
    "QLineEdit{color:#fff;background:rgba(8,8,8,190);border:0;border-top:1px solid #3a3a3a;padding:12px;font-size:14px}");

  // -------- left: profile row + chat list --------
  list_ = new QListWidget;
  profile_ = new QPushButton("Me");
  profile_->setStyleSheet("background:rgba(0,0,0,220);color:#fff;border:0;padding:12px;text-align:left;font-weight:bold");
  connect(profile_, &QPushButton::clicked, this, [this]{
    if (!linked_) { QMessageBox::information(this, "My profile", "You are not linked yet. Type your phone number with country code in the box at the bottom and press Enter."); return; }
    QMessageBox::information(this, "My profile", meText_.isEmpty() ? "Loading your profile..." : meText_);
  });
  logoutBtn_ = new QPushButton("Log out");
  logoutBtn_->setStyleSheet("background:rgba(28,28,28,235);color:#fff;border:0;padding:12px");
  connect(logoutBtn_, &QPushButton::clicked, this, [this]{
    if (!linked_) return;
    if (QMessageBox::question(this, "Log out", "Unlink this device from WhatsApp?") == QMessageBox::Yes)
      sendCmd({{"cmd", "logout"}});
  });
  auto* topRow = new QHBoxLayout; topRow->setSpacing(0);
  topRow->addWidget(profile_, 1); topRow->addWidget(logoutBtn_);
  auto* left = new QVBoxLayout; left->setSpacing(0); left->setContentsMargins(0, 0, 0, 0);
  left->addLayout(topRow); left->addWidget(list_);
  auto* leftW = new QWidget; leftW->setLayout(left); leftW->setFixedWidth(300);

  // -------- right: title bar, pairing code, messages, reply bar, input --------
  title_ = new QLabel("WhatsApp Police");
  title_->setObjectName("t");
  title_->setWordWrap(true);

  bgBtn_ = new QPushButton("Background");
  bgBtn_->setStyleSheet("background:rgba(28,28,28,235);color:#fff;border:0;padding:12px");
  connect(bgBtn_, &QPushButton::clicked, this, [this]{
    QString f = QFileDialog::getOpenFileName(this, "App background", QString(), "Images (*.png *.jpg *.jpeg *.bmp)");
    if (f.isEmpty()) return;
    QSettings().setValue("bg", f);
    applyBg(f);
  });

  newCodeBtn_ = new QPushButton("New code");
  newCodeBtn_->setStyleSheet("background:#1f6f3a;color:#fff;border:0;padding:12px;font-weight:bold");
  newCodeBtn_->hide();
  connect(newCodeBtn_, &QPushButton::clicked, this, [this]{
    if (lastPhone_.isEmpty()) return;
    title_->setText("Asking for a new pairing code...");
    codeLabel_->hide();
    sendCmd({{"cmd", "pair"}, {"phone", lastPhone_}});
  });

  codeLabel_ = new QLabel;
  codeLabel_->setObjectName("code");
  codeLabel_->setAlignment(Qt::AlignCenter);
  codeLabel_->hide();

  msgs_ = new QListWidget;
  msgs_->setObjectName("m");
  msgs_->setWordWrap(true);
  msgs_->setVerticalScrollMode(QAbstractItemView::ScrollPerPixel);
  msgs_->viewport()->installEventFilter(this);
  msgs_->setContextMenuPolicy(Qt::NoContextMenu);
  msgs_->viewport()->setAutoFillBackground(false);

  replyBar_ = new QLabel;
  replyBar_->setObjectName("r");
  replyX_ = new QPushButton("X");
  replyX_->setFlat(true);
  replyX_->setStyleSheet("color:#fff;padding:6px 12px;background:rgba(28,28,28,235);border:0");
  connect(replyX_, &QPushButton::clicked, this, &MainWindow::clearReply);
  auto* rb = new QWidget;
  auto* rl = new QHBoxLayout(rb);
  rl->setContentsMargins(0, 0, 0, 0); rl->setSpacing(0);
  rl->addWidget(replyBar_, 1); rl->addWidget(replyX_);
  rb->hide();
  replyW_ = rb;

  input_ = new QLineEdit;
  input_->setPlaceholderText("Phone number, e.g. +201234567890");

  auto* bar = new QHBoxLayout; bar->setSpacing(0);
  bar->addWidget(title_, 1); bar->addWidget(newCodeBtn_); bar->addWidget(bgBtn_);
  auto* right = new QVBoxLayout; right->setSpacing(0); right->setContentsMargins(0, 0, 0, 0);
  right->addLayout(bar); right->addWidget(codeLabel_, 1); right->addWidget(msgs_);
  right->addWidget(replyW_); right->addWidget(input_);

  auto* h = new QHBoxLayout(this); h->setSpacing(0); h->setContentsMargins(0, 0, 0, 0);
  h->addWidget(leftW); h->addLayout(right, 1);

  connect(input_, &QLineEdit::returnPressed, this, &MainWindow::submit);
  connect(list_, &QListWidget::currentRowChanged, this, [this](int r){
    if (r >= 0) openChat(list_->item(r)->data(Qt::UserRole).toString());
  });
  connect(list_, &QListWidget::itemClicked, this, [this](QListWidgetItem* it){
    if (it) openChat(it->data(Qt::UserRole).toString());
  });

  startBridge();
}

MainWindow::~MainWindow() {
  if (proc_) {
    if (proc_->state() == QProcess::Running) {
      proc_->write("{\"cmd\":\"quit\"}\n");
      proc_->waitForFinished(800);
      proc_->kill();
    }
  }
}

void MainWindow::paintEvent(QPaintEvent*) {
  QPainter p(this);
  if (!bg_.isNull()) {
    // aspect-fill the chosen picture across the whole window, then dim it
    QPixmap sc = bg_.scaled(size(), Qt::KeepAspectRatioByExpanding, Qt::SmoothTransformation);
    p.drawPixmap((width() - sc.width()) / 2, (height() - sc.height()) / 2, sc);
    p.fillRect(rect(), QColor(0, 0, 0, 130));
  } else {
    p.fillRect(rect(), QColor(0, 0, 0, 130));
  }
}

void MainWindow::showEvent(QShowEvent*) {
#ifdef _WIN32
  HWND h = (HWND)winId();
  int t = 3; // DWMSBT_TRANSIENTWINDOW = acrylic blur (Windows 11)
  DwmSetWindowAttribute(h, 38, &t, sizeof(t));
  MARGINS m = {-1, -1, -1, -1};
  DwmExtendFrameIntoClientArea(h, &m);
#endif
}

// ---------------- bridge ----------------

void MainWindow::startBridge() {
  proc_ = new QProcess(this);
  QString dir = QStandardPaths::writableLocation(QStandardPaths::AppDataLocation);
  QDir().mkpath(dir);
  QString exe = QApplication::applicationDirPath() + "/wapolice-bridge.exe";
  if (!QFile::exists(exe)) exe = QApplication::applicationDirPath() + "/wapolice-bridge";
  connect(proc_, &QProcess::readyReadStandardOutput, this, [this]{
    while (proc_->canReadLine()) {
      QString line = QString::fromUtf8(proc_->readLine()).trimmed();
      if (line.isEmpty()) continue;
      QJsonObject o = QJsonDocument::fromJson(line.toUtf8()).object();
      if (!o.isEmpty()) onEvent(o);
    }
  });
  connect(proc_, &QProcess::readyReadStandardError, this, [this, dir]{
    QFile f(dir + "/bridge.log");
    if (f.open(QIODevice::Append)) {
      f.write(proc_->readAllStandardError());
      f.close();
    }
  });
  connect(proc_, QOverload<int, QProcess::ExitStatus>::of(&QProcess::finished), this, [this](int, QProcess::ExitStatus){
    if (linked_) title_->setText("Connection process stopped - close the app and open it again");
  });
  proc_->start(exe, {dir});
  if (!proc_->waitForStarted(6000)) {
    title_->setText("Cannot start wapolice-bridge.exe - keep it in the same folder as the app");
  }
}

void MainWindow::sendCmd(const QJsonObject& o) {
  if (!proc_ || proc_->state() != QProcess::Running) return;
  proc_->write(QJsonDocument(o).toJson(QJsonDocument::Compact) + "\n");
}

void MainWindow::onEvent(const QJsonObject& o) {
  QString ev = o["ev"].toString();
  if (ev == "state") {
    QString s = o["state"].toString();
    if (s == "connecting") {
      if (!linked_) showPairPage("Connecting to WhatsApp...");
    } else if (s == "awaiting_phone") {
      if (!linked_) showPairPage("Enter your phone number with country code, then press Enter");
    } else if (s == "connected") {
      bool was = linked_;
      linked_ = true;
      showChatPage();
      if (!was) sendCmd({{"cmd", "chats"}});
    } else if (s == "disconnected") {
      title_->setText("Disconnected - reconnecting...");
    } else if (s == "logged_out") {
      linked_ = false; cur_.clear(); mode_ = "pair"; meText_.clear();
      list_->clear(); msgs_->clear(); clearReply();
      profile_->setText("Me");
      showPairPage("Logged out. Close the app and open it again to link a number.");
    }
  } else if (ev == "me") {
    QString name = o["name"].toString();
    QString phone = o["phone"].toString();
    meText_ = QStringList{name, phone}.filter(QRegularExpression(".")).join("\n");
    if (!name.isEmpty()) profile_->setText(name);
  } else if (ev == "pairing") {
    codeLabel_->setText(o["code"].toString());
    codeLabel_->show();
    newCodeBtn_->show();
    title_->setText("On your phone: WhatsApp > Settings > Linked devices > Link a device > Link with phone number instead, then type this code. It expires in about 2 minutes - press New code for another.");
  } else if (ev == "pair_status") {
    title_->setText(o["text"].toString());
  } else if (ev == "pair_error") {
    codeLabel_->hide();
    title_->setText("Pairing failed: " + o["error"].toString());
  } else if (ev == "chats") {
    setChats(o["chats"].toArray());
  } else if (ev == "messages") {
    if (o["chat"].toString() == cur_) showMessages(cur_, o["messages"].toArray());
  } else if (ev == "message") {
    if (o["chat"].toString() == cur_ && !cur_.isEmpty())
      sendCmd({{"cmd", "messages"}, {"chat", cur_}, {"limit", 200}});
  } else if (ev == "send_failed") {
    QMessageBox::warning(this, "Send failed", o["error"].toString());
  } else if (ev == "error") {
    title_->setText("Error: " + o["text"].toString());
  }
}

// ---------------- pages ----------------

void MainWindow::showPairPage(const QString& hint) {
  mode_ = "pair";
  input_->setPlaceholderText("Phone number, e.g. +201234567890");
  title_->setText("WhatsApp Police - " + hint);
  title_->show();
}

void MainWindow::showChatPage() {
  mode_ = "chat";
  input_->setPlaceholderText("Write a message...");
  input_->setEchoMode(QLineEdit::Normal);
  codeLabel_->hide();
  newCodeBtn_->hide();
  title_->setText("WhatsApp Police");
}

// ---------------- chat list ----------------

void MainWindow::setChats(const QJsonArray& a) {
  QString keep = cur_;
  list_->blockSignals(true);
  list_->clear();
  names_.clear();
  isGroup_.clear();
  for (const auto& v : a) {
    QJsonObject c = v.toObject();
    QString jid = c["jid"].toString();
    QString name = c["name"].toString();
    if (name.isEmpty()) name = jid;
    int unread = c["unread"].toInt();
    QString label = unread > 0 ? QString("%1  (%2)").arg(name).arg(unread) : name;
    QString preview = c["lastText"].toString();
    auto* it = new QListWidgetItem(preview.isEmpty() ? label : label + "\n" + preview);
    it->setData(Qt::UserRole, jid);
    it->setData(Qt::UserRole + 1, c["isGroup"].toBool());
    list_->addItem(it);
    names_[jid] = name;
    isGroup_[jid] = c["isGroup"].toBool();
  }
  list_->blockSignals(false);
  if (!keep.isEmpty()) {
    for (int i = 0; i < list_->count(); ++i) {
      if (list_->item(i)->data(Qt::UserRole).toString() == keep) {
        list_->setCurrentRow(i);
        break;
      }
    }
  }
}

void MainWindow::openChat(const QString& jid) {
  if (jid.isEmpty() || jid == cur_) return;
  cur_ = jid;
  curGroup_ = isGroup_.value(jid);
  clearReply();
  msgs_->clear();
  title_->setText(names_.value(jid, jid));
  sendCmd({{"cmd", "messages"}, {"chat", jid}, {"limit", 200}});
}

// ---------------- messages ----------------

QString MainWindow::senderLabel(const QJsonObject& m) const {
  if (m["fromMe"].toBool() || !curGroup_) return QString();
  QString name = m["senderName"].toString();
  if (!name.isEmpty()) return name;
  QString s = m["sender"].toString();
  QString user = s.section('@', 0, 0).section(':', 0, 0);
  return user.isEmpty() ? QString() : "+" + user;
}

void MainWindow::showMessages(const QString& jid, const QJsonArray& a) {
  if (jid != cur_) return;
  msgs_->clear();
  for (const auto& v : a) appendMessage(v.toObject());
  msgs_->scrollToBottom();
}

void MainWindow::appendMessage(const QJsonObject& m) {
  QString body = m["text"].toString();
  QString quote = m["quotedText"].toString();
  QString label = senderLabel(m);
  QString text;
  if (!label.isEmpty()) text += label + "\n";
  if (!quote.isEmpty()) text += QString::fromUtf8("\xE2\x86\xA9 ") + quote + "\n";
  text += body;
  bool out = m["fromMe"].toBool();
  auto* it = new QListWidgetItem(text);
  it->setData(Qt::UserRole, m["id"].toString());
  it->setData(Qt::UserRole + 1, body);
  it->setData(Qt::UserRole + 2, m["sender"].toString());
  it->setBackground(QColor(out ? "#2b2b2b" : "#262626"));
  it->setForeground(QColor("#fff"));
  it->setTextAlignment(out ? Qt::AlignRight : Qt::AlignLeft);
  msgs_->addItem(it);
}

void MainWindow::setReply(QListWidgetItem* it, bool pin) {
  replyId_ = it->data(Qt::UserRole).toString();
  replySender_ = it->data(Qt::UserRole + 2).toString();
  replyText_ = it->data(Qt::UserRole + 1).toString().left(80);
  pinned_ = pin;
  replyBar_->setText((pin ? "Pinned reply: " : "Replying to: ") + replyText_);
  replyW_->show();
  input_->setFocus();
}

void MainWindow::clearReply() {
  replyId_.clear();
  replySender_.clear();
  replyText_.clear();
  pinned_ = false;
  if (replyW_) replyW_->hide();
}

bool MainWindow::eventFilter(QObject* o, QEvent* e) {
  if (o != msgs_->viewport()) return false;
  if (e->type() != QEvent::ContextMenu && e->type() != QEvent::MouseButtonPress) return false;
  QPoint pos;
  if (auto* me = dynamic_cast<QMouseEvent*>(e)) {
    if (e->type() == QEvent::MouseButtonPress && me->button() != Qt::RightButton) return false;
    pos = me->pos();
  } else {
    pos = QCursor::pos();
    pos = msgs_->viewport()->mapFromGlobal(pos);
  }
  auto* it = msgs_->itemAt(pos);
  if (!it) return false;
  QMenu menu;
  auto* replyAct = menu.addAction("Reply");
  auto* pinAct = menu.addAction(pinned_ ? "Unpin reply" : "Pin reply");
  QAction* chosen = menu.exec(QCursor::pos());
  if (chosen == replyAct) setReply(it, false);
  else if (chosen == pinAct) { if (pinned_) clearReply(); else setReply(it, true); }
  return true;
}

// ---------------- sending ----------------

void MainWindow::submit() {
  QString v = input_->text().trimmed();
  if (mode_ == "pair") {
    QString phone = v;
    phone.remove(QRegularExpression("[^0-9]"));
    if (phone.size() < 8) { title_->setText("Enter the full number with country code, e.g. +201234567890"); return; }
    lastPhone_ = phone;
    input_->clear();
    codeLabel_->hide();
    title_->setText("Requesting a pairing code for +" + phone + " ...");
    sendCmd({{"cmd", "pair"}, {"phone", phone}});
    return;
  }
  if (v.isEmpty() || cur_.isEmpty()) return;
  QJsonObject cmd{{"cmd", "send"}, {"chat", cur_}, {"text", v}};
  if (!replyId_.isEmpty()) {
    cmd["quoteId"] = replyId_;
    cmd["quoteSender"] = replySender_;
    cmd["quoteText"] = replyText_;
  }
  sendCmd(cmd);
  input_->clear();
  if (!pinned_) clearReply();
}

void MainWindow::applyBg(const QString& f) {
  QPixmap pm(f);
  if (pm.isNull()) return;
  bg_ = pm;
  update();
}
