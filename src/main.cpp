#include <QApplication>
#include <QSettings>
#include <QFontDatabase>
#include <QFont>
#include "mainwindow.h"

int main(int argc, char** argv) {
  QApplication a(argc, argv);
  a.setApplicationName("WhatsAppPolice");
  a.setOrganizationName("WhatsAppPolice");
  int fid = QFontDatabase::addApplicationFont(":/Inter.ttf");
  if (fid >= 0) a.setFont(QFont(QFontDatabase::applicationFontFamilies(fid).value(0), 10));
  MainWindow w;
  w.show();
  return a.exec();
}
